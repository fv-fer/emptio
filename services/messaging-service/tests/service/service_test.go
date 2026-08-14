package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/messaging-service/internal/model"
	"github.com/fv-fer/emptio/services/messaging-service/internal/service"
	"github.com/redis/go-redis/v9"
)

// mockRepo implements service.Repository.
type mockRepo struct {
	convs          []*model.Conversation
	msgs           []*model.Message
	createConvErr  error
	isParticipant  bool
	convErr        error
	lastErr        error
	createMsgErr   error
	listMsgsErr    error
	createdConvIDs []string
	createdMsgIDs  []string
}

func (m *mockRepo) CreateConversation(_ context.Context, c *model.Conversation) error {
	if m.createConvErr != nil {
		return m.createConvErr
	}
	for _, ex := range m.convs {
		if ex.ListingID == c.ListingID && ex.BuyerID == c.BuyerID {
			return sharederrors.ErrConflict
		}
	}
	m.createdConvIDs = append(m.createdConvIDs, c.ID)
	m.convs = append(m.convs, c)
	return nil
}

func (m *mockRepo) GetConversation(_ context.Context, id string) (*model.Conversation, error) {
	if m.convErr != nil {
		return nil, m.convErr
	}
	for _, c := range m.convs {
		if c.ID == id {
			return c, nil
		}
	}
	return nil, nil
}

func (m *mockRepo) ListConversations(_ context.Context, userID string) ([]*model.Conversation, error) {
	var out []*model.Conversation
	for _, c := range m.convs {
		if c.BuyerID == userID || c.SellerID == userID {
			out = append(out, c)
		}
	}
	return out, nil
}

func (m *mockRepo) IsParticipant(_ context.Context, _ string, _ string) (bool, error) {
	return m.isParticipant, nil
}

func (m *mockRepo) LastMessage(_ context.Context, conversationID string) (*model.Message, error) {
	if m.lastErr != nil {
		return nil, m.lastErr
	}
	for i := len(m.msgs) - 1; i >= 0; i-- {
		if m.msgs[i].ConversationID == conversationID {
			return m.msgs[i], nil
		}
	}
	return nil, nil
}

func (m *mockRepo) CreateMessage(_ context.Context, msg *model.Message) error {
	if m.createMsgErr != nil {
		return m.createMsgErr
	}
	m.createdMsgIDs = append(m.createdMsgIDs, msg.ID)
	m.msgs = append(m.msgs, msg)
	return nil
}

func (m *mockRepo) ListMessages(_ context.Context, conversationID string, limit, offset int) ([]*model.Message, error) {
	if m.listMsgsErr != nil {
		return nil, m.listMsgsErr
	}
	var out []*model.Message
	for _, msg := range m.msgs {
		if msg.ConversationID == conversationID {
			out = append(out, msg)
		}
	}
	return out, nil
}

// mockPub implements service.Publisher.
type mockPub struct {
	events []model.MessageCreatedEvent
	err    error
}

func (m *mockPub) PublishCreated(_ context.Context, evt model.MessageCreatedEvent) error {
	m.events = append(m.events, evt)
	return m.err
}

// mockRedis implements service.RedisPubSub (Publish returns *redis.IntCmd).
type mockRedis struct {
	published []string // channel:payload pairs
	err       error
}

func (m *mockRedis) Publish(_ context.Context, channel string, msg any) *redis.IntCmd {
	cmd := redis.NewIntCmd(context.Background(), "publish", channel, msg)
	if m.err != nil {
		cmd.SetErr(m.err)
		return cmd
	}
	m.published = append(m.published, channel)
	return cmd
}

func newSvc(repo *mockRepo, pub *mockPub, rds *mockRedis) *service.Service {
	return service.New(repo, pub, rds, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestCreateConversationSuccess(t *testing.T) {
	repo := &mockRepo{}
	svc := newSvc(repo, &mockPub{}, &mockRedis{})

	c, err := svc.CreateConversation(context.Background(), "lst-1", "buyer-1", "seller-1")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if c.ID == "" || c.ListingID != "lst-1" || c.BuyerID != "buyer-1" || c.SellerID != "seller-1" {
		t.Fatalf("conversation = %+v", c)
	}
	if len(repo.createdConvIDs) != 1 {
		t.Fatalf("created %d conversations, want 1", len(repo.createdConvIDs))
	}
}

func TestCreateConversationValidation(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{}, &mockRedis{})

	tests := []struct {
		name                        string
		listingID, buyerID, sellerID string
	}{
		{"missing listing", "", "b", "s"},
		{"missing seller", "l", "b", ""},
		{"buyer==seller", "l", "b", "b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := svc.CreateConversation(context.Background(), tt.listingID, tt.buyerID, tt.sellerID)
			var appErr *sharederrors.AppError
			if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
				t.Fatalf("want invalid_input, got %v", err)
			}
		})
	}
}

func TestCreateConversationConflict(t *testing.T) {
	repo := &mockRepo{convs: []*model.Conversation{{ID: "c-1", ListingID: "lst-1", BuyerID: "buyer-1", SellerID: "seller-1"}}}
	svc := newSvc(repo, &mockPub{}, &mockRedis{})

	_, err := svc.CreateConversation(context.Background(), "lst-1", "buyer-1", "seller-2")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeConflict {
		t.Fatalf("want conflict, got %v", err)
	}
}

func TestSendMessageSuccess(t *testing.T) {
	repo := &mockRepo{isParticipant: true}
	pub := &mockPub{}
	rds := &mockRedis{}
	svc := newSvc(repo, pub, rds)

	m, err := svc.SendMessage(context.Background(), "user-1", "conv-1", "hello")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if m.ID == "" || m.ConversationID != "conv-1" || m.SenderID != "user-1" || m.Text != "hello" {
		t.Fatalf("message = %+v", m)
	}
	// Persisted.
	if len(repo.createdMsgIDs) != 1 || repo.createdMsgIDs[0] != m.ID {
		t.Fatalf("created message ids = %v", repo.createdMsgIDs)
	}
	// Kafka event published with the right fields.
	if len(pub.events) != 1 {
		t.Fatalf("published %d events, want 1", len(pub.events))
	}
	if pub.events[0].ConversationID != "conv-1" || pub.events[0].SenderID != "user-1" || pub.events[0].Text != "hello" {
		t.Fatalf("event = %+v", pub.events[0])
	}
	// Redis fanout to the chat channel.
	if len(rds.published) != 1 || rds.published[0] != "chat:conv-1" {
		t.Fatalf("redis published = %v, want [chat:conv-1]", rds.published)
	}
}

func TestSendMessageNonParticipant(t *testing.T) {
	repo := &mockRepo{isParticipant: false}
	svc := newSvc(repo, &mockPub{}, &mockRedis{})

	_, err := svc.SendMessage(context.Background(), "user-1", "conv-1", "hi")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("want not_found, got %v", err)
	}
	if len(repo.createdMsgIDs) != 0 {
		t.Fatal("message persisted for non-participant")
	}
}

func TestSendMessageEmptyText(t *testing.T) {
	repo := &mockRepo{isParticipant: true}
	svc := newSvc(repo, &mockPub{}, &mockRedis{})

	_, err := svc.SendMessage(context.Background(), "user-1", "conv-1", "  ")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("want invalid_input, got %v", err)
	}
}

func TestSendMessagePublishFailureLoggedNotFatal(t *testing.T) {
	repo := &mockRepo{isParticipant: true}
	svc := newSvc(repo, &mockPub{err: errors.New("kafka down")}, &mockRedis{})

	m, err := svc.SendMessage(context.Background(), "user-1", "conv-1", "hi")
	if err != nil {
		t.Fatalf("send must succeed despite publish failure, got %v", err)
	}
	if m.Text != "hi" {
		t.Fatalf("message = %+v", m)
	}
	if len(repo.createdMsgIDs) != 1 {
		t.Fatalf("message not persisted: %v", repo.createdMsgIDs)
	}
}

func TestListMessagesOwnership(t *testing.T) {
	repo := &mockRepo{isParticipant: true, msgs: []*model.Message{
		{ID: "m1", ConversationID: "conv-1", SenderID: "u1", Text: "a"},
		{ID: "m2", ConversationID: "conv-1", SenderID: "u2", Text: "b"},
	}}
	svc := newSvc(repo, &mockPub{}, &mockRedis{})

	list, err := svc.ListMessages(context.Background(), "u1", "conv-1", 50, 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d messages, want 2", len(list))
	}
}

func TestListMessagesNonParticipant(t *testing.T) {
	repo := &mockRepo{isParticipant: false}
	svc := newSvc(repo, &mockPub{}, &mockRedis{})

	_, err := svc.ListMessages(context.Background(), "u1", "conv-1", 50, 0)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("want not_found, got %v", err)
	}
}

func TestRelayTypingPublishesToTypingChannel(t *testing.T) {
	rds := &mockRedis{}
	svc := newSvc(&mockRepo{}, &mockPub{}, rds)

	svc.RelayTyping(context.Background(), "conv-1", "user-1")
	if len(rds.published) != 1 || rds.published[0] != "chat:conv-1:typing" {
		t.Fatalf("redis published = %v, want [chat:conv-1:typing]", rds.published)
	}
}

func TestConversationIDs(t *testing.T) {
	repo := &mockRepo{convs: []*model.Conversation{
		{ID: "c1", BuyerID: "u1", SellerID: "u2"},
		{ID: "c2", BuyerID: "u2", SellerID: "u1"},
		{ID: "c3", BuyerID: "u3", SellerID: "u1"},
	}}
	svc := newSvc(repo, &mockPub{}, &mockRedis{})

	ids, err := svc.ConversationIDs(context.Background(), "u1")
	if err != nil {
		t.Fatalf("ids: %v", err)
	}
	if len(ids) != 3 {
		t.Fatalf("got %d ids, want 3", len(ids))
	}
}
