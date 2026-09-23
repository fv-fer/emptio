package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	sharedmedia "github.com/fv-fer/emptio/internal/pkg/media"
	"github.com/fv-fer/emptio/services/messaging-service/internal/model"
	"github.com/fv-fer/emptio/services/messaging-service/internal/service"
	"github.com/redis/go-redis/v9"
)

// mockRepo implements service.Repository.
type mockRepo struct {
	convs             []*model.Conversation
	msgs              []*model.Message
	atts              []*model.Attachment
	attConvs          map[string]string // attachmentID -> conversationID
	createConvErr     error
	isParticipant     bool
	convErr           error
	lastErr           error
	createMsgErr      error
	listMsgsErr       error
	createdConvIDs    []string
	createdMsgIDs     []string
	createdAttIDs     []string
	gotConvLimit      int
	gotLastMessageIDs []string
	markedRead        []string
	markedAt          time.Time
	markReadErr       error
	unread            map[string]int
	unreadErr         error
	// The reservation projection, as this mock's in-memory copy of it: one row
	// per listing, keyed by listing id.
	holds       map[string]mockHold
	holdsErr    error
	pruneCutoff time.Time
}

// mockHold is one projected hold.
type mockHold struct {
	reservationID, buyerID, sellerID string
	endsAt                           time.Time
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

func (m *mockRepo) ListConversationsPage(_ context.Context, _ string, limit int, _ *time.Time, _ string) ([]*model.Conversation, error) {
	m.gotConvLimit = limit
	out := m.convs
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, m.convErr
}

func (m *mockRepo) LastMessages(_ context.Context, ids []string) (map[string]*model.Message, error) {
	m.gotLastMessageIDs = ids
	out := map[string]*model.Message{}
	for _, m2 := range m.msgs {
		for _, id := range ids {
			if m2.ConversationID == id {
				if cur, ok := out[id]; !ok || m2.CreatedAt.After(cur.CreatedAt) {
					out[id] = m2
				}
			}
		}
	}
	return out, m.lastErr
}

func (m *mockRepo) MarkRead(_ context.Context, conversationID, userID string, at time.Time) error {
	m.markedRead = append(m.markedRead, conversationID+"/"+userID)
	m.markedAt = at
	return m.markReadErr
}

func (m *mockRepo) UnreadCounts(_ context.Context, _ string) (map[string]int, error) {
	return m.unread, m.unreadErr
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

func (m *mockRepo) CreateAttachment(_ context.Context, a *model.Attachment, conversationID string) error {
	m.createdAttIDs = append(m.createdAttIDs, a.ID)
	m.atts = append(m.atts, a)
	if m.attConvs == nil {
		m.attConvs = map[string]string{}
	}
	m.attConvs[a.ID] = conversationID
	return nil
}

func (m *mockRepo) GetAttachment(_ context.Context, id string) (*model.Attachment, error) {
	for _, a := range m.atts {
		if a.ID == id {
			return a, nil
		}
	}
	return nil, nil
}

func (m *mockRepo) IsAttachmentInConversation(_ context.Context, attID, conversationID string) (bool, error) {
	return m.attConvs != nil && m.attConvs[attID] == conversationID, nil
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
	published []string // channels
	payloads  []string // the raw frames published on them, in order
	err       error
}

func (m *mockRedis) Publish(_ context.Context, channel string, msg any) *redis.IntCmd {
	cmd := redis.NewIntCmd(context.Background(), "publish", channel, msg)
	if m.err != nil {
		cmd.SetErr(m.err)
		return cmd
	}
	m.published = append(m.published, channel)
	m.payloads = append(m.payloads, fmt.Sprintf("%v", msg))
	return cmd
}

// mockStorage implements service.Storage.
type mockStorage struct {
	puts       []string // keys
	putErr     error
	presigned  map[string]string // key -> url
	presignErr error
	get        map[string][]byte // key -> bytes
	getErr     error
}

func (m *mockStorage) EnsureBucket(_ context.Context, _ string) error { return nil }

func (m *mockStorage) Put(_ context.Context, _ string, key string, _ io.Reader, _ int64, _ string) error {
	if m.putErr != nil {
		return m.putErr
	}
	m.puts = append(m.puts, key)
	return nil
}

func (m *mockStorage) Get(_ context.Context, _ string, key string) ([]byte, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	return m.get[key], nil
}

func (m *mockStorage) PresignedURL(_ context.Context, _ string, key string, _ time.Duration) (string, error) {
	if m.presignErr != nil {
		return "", m.presignErr
	}
	if u, ok := m.presigned[key]; ok {
		return u, nil
	}
	return "https://presigned/" + key, nil
}

// mockProcessor produces real files so UploadAttachment can stat/put them.
type mockProcessor struct {
	err error
}

func (m *mockProcessor) Process(_ context.Context, _ string, outDir, _ string) (map[string]string, error) {
	if m.err != nil {
		return nil, m.err
	}
	sizes := map[string]string{}
	for _, name := range []string{"thumb", "web", "hd"} {
		path := filepath.Join(outDir, name+".webp")
		if err := os.WriteFile(path, []byte("webp"), 0o644); err != nil {
			return nil, err
		}
		sizes[name] = path
	}
	return sizes, nil
}

// ── the reservation projection ─────────────────────────────────────────────
//
// The mock mirrors the repository's MEANING rather than its columns: the row is
// the fact, the deadline is what it means, and a row whose deadline has passed
// holds nothing.

func (m *mockRepo) UpsertReservation(_ context.Context, listingID, reservationID, buyerID, sellerID string, endsAt time.Time) error {
	if m.holdsErr != nil {
		return m.holdsErr
	}
	if m.holds == nil {
		m.holds = map[string]mockHold{}
	}
	m.holds[listingID] = mockHold{reservationID: reservationID, buyerID: buyerID, sellerID: sellerID, endsAt: endsAt}
	return nil
}

func (m *mockRepo) DeleteReservation(_ context.Context, listingID string) (bool, error) {
	if m.holdsErr != nil {
		return false, m.holdsErr
	}
	if _, ok := m.holds[listingID]; !ok {
		return false, nil
	}
	delete(m.holds, listingID)
	return true, nil
}

func (m *mockRepo) ActiveHold(_ context.Context, listingID string) (string, bool, error) {
	if m.holdsErr != nil {
		return "", false, m.holdsErr
	}
	h, ok := m.holds[listingID]
	if !ok || !h.endsAt.After(time.Now()) {
		return "", false, nil
	}
	return h.buyerID, true, nil
}

func (m *mockRepo) PruneExpiredReservations(_ context.Context, olderThan time.Time) (int, error) {
	if m.holdsErr != nil {
		return 0, m.holdsErr
	}
	m.pruneCutoff = olderThan
	n := 0
	for id, h := range m.holds {
		if h.endsAt.Before(olderThan) {
			delete(m.holds, id)
			n++
		}
	}
	return n, nil
}

func newSvc(repo *mockRepo, pub *mockPub, rds *mockRedis, st *mockStorage, proc sharedmedia.Processor) *service.Service {
	return service.New(repo, pub, rds, st, proc, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func newTestSvc() (*mockRepo, *mockPub, *mockRedis, *mockStorage, *service.Service) {
	repo := &mockRepo{}
	pub := &mockPub{}
	rds := &mockRedis{}
	st := &mockStorage{presigned: map[string]string{}}
	svc := newSvc(repo, pub, rds, st, &mockProcessor{})
	return repo, pub, rds, st, svc
}

// send is the shorthand the SendMessage tests use: plain chat text, no
// attachment and no sale-confirmation marker (empty kind/listing_id mean the
// ordinary text message).
func send(ctx context.Context, svc *service.Service, userID, convID, text string) (*model.Message, error) {
	return svc.SendMessage(ctx, userID, convID, text, "", "", nil)
}

// strPtr builds the nullable listing_id the sale-confirmation path expects.
func strPtr(s string) *string { return &s }

func TestCreateConversationSuccess(t *testing.T) {
	repo := &mockRepo{}
	svc := newSvc(repo, &mockPub{}, &mockRedis{}, &mockStorage{}, &mockProcessor{})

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
	svc := newSvc(&mockRepo{}, &mockPub{}, &mockRedis{}, &mockStorage{}, &mockProcessor{})

	tests := []struct {
		name                         string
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
	svc := newSvc(repo, &mockPub{}, &mockRedis{}, &mockStorage{}, &mockProcessor{})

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
	svc := newSvc(repo, pub, rds, &mockStorage{}, &mockProcessor{})

	m, err := send(context.Background(), svc, "user-1", "conv-1", "hello")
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
	svc := newSvc(repo, &mockPub{}, &mockRedis{}, &mockStorage{}, &mockProcessor{})

	_, err := send(context.Background(), svc, "user-1", "conv-1", "hi")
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
	svc := newSvc(repo, &mockPub{}, &mockRedis{}, &mockStorage{}, &mockProcessor{})

	_, err := send(context.Background(), svc, "user-1", "conv-1", "  ")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("want invalid_input, got %v", err)
	}
}

// wantsBadRequest asserts the error a caller sees as HTTP 400 invalid_input.
func wantsBadRequest(t *testing.T, err error) {
	t.Helper()
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("want an app error, got %v", err)
	}
	if appErr.Code != sharederrors.ErrCodeInvalidInput || appErr.HTTPStatus() != http.StatusBadRequest {
		t.Fatalf("want 400 invalid_input, got %s/%d", appErr.Code, appErr.HTTPStatus())
	}
}

// A message with no kind is ordinary chat text, and the marker never leaks
// onto it — neither into the row nor into the live frame.
func TestSendMessageDefaultsToText(t *testing.T) {
	repo := &mockRepo{isParticipant: true}
	rds := &mockRedis{}
	svc := newSvc(repo, &mockPub{}, rds, &mockStorage{}, &mockProcessor{})

	m, err := send(context.Background(), svc, "user-1", "conv-1", "hi")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if m.Kind != model.MessageKindText {
		t.Fatalf("kind = %q, want %q", m.Kind, model.MessageKindText)
	}
	if m.ListingID != nil {
		t.Fatalf("listing_id = %q, want nil", *m.ListingID)
	}
	if len(repo.msgs) != 1 || repo.msgs[0].Kind != model.MessageKindText {
		t.Fatalf("persisted = %+v, want kind text", repo.msgs)
	}

	var frame map[string]any
	if err := json.Unmarshal([]byte(rds.payloads[0]), &frame); err != nil {
		t.Fatalf("fanout frame: %v", err)
	}
	if frame["kind"] != model.MessageKindText {
		t.Fatalf("frame kind = %v, want text", frame["kind"])
	}
	if _, ok := frame["listing_id"]; ok {
		t.Fatalf("frame carries listing_id for a text message: %v", frame)
	}
}

// A sale-confirmation request carries the listing it asks about, over REST and
// over the socket alike — the chat renders its "confirm" button from these two
// fields, so a frame missing them would be a buttonless message for whoever
// reads it live.
func TestSendMessageSaleConfirmation(t *testing.T) {
	repo := &mockRepo{isParticipant: true}
	pub := &mockPub{}
	rds := &mockRedis{}
	svc := newSvc(repo, pub, rds, &mockStorage{}, &mockProcessor{})

	m, err := svc.SendMessage(context.Background(), "seller-1", "conv-1", "confirm please", "",
		model.MessageKindSaleConfirmation, strPtr("lst-1"))
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if m.Kind != model.MessageKindSaleConfirmation {
		t.Fatalf("kind = %q", m.Kind)
	}
	if m.ListingID == nil || *m.ListingID != "lst-1" {
		t.Fatalf("listing_id = %v, want lst-1", m.ListingID)
	}
	if len(repo.msgs) != 1 || repo.msgs[0].ListingID == nil || *repo.msgs[0].ListingID != "lst-1" {
		t.Fatalf("persisted = %+v, want the listing id", repo.msgs)
	}

	var frame map[string]any
	if err := json.Unmarshal([]byte(rds.payloads[0]), &frame); err != nil {
		t.Fatalf("fanout frame: %v", err)
	}
	if frame["kind"] != model.MessageKindSaleConfirmation || frame["listing_id"] != "lst-1" {
		t.Fatalf("fanout frame = %v, want kind + listing_id", frame)
	}
}

// The kind/listing_id pair is validated as a pair: an unknown kind, a
// confirmation without a listing, and a listing on ordinary text are all
// rejected before anything is persisted.
func TestSendMessageKindValidation(t *testing.T) {
	tests := []struct {
		name      string
		kind      string
		listingID *string
	}{
		{"unknown kind", "invoice", nil},
		{"sale confirmation without listing", model.MessageKindSaleConfirmation, nil},
		{"sale confirmation with empty listing", model.MessageKindSaleConfirmation, strPtr("  ")},
		{"text with a listing", model.MessageKindText, strPtr("lst-1")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &mockRepo{isParticipant: true}
			svc := newSvc(repo, &mockPub{}, &mockRedis{}, &mockStorage{}, &mockProcessor{})

			_, err := svc.SendMessage(context.Background(), "user-1", "conv-1", "hi", "", tt.kind, tt.listingID)
			wantsBadRequest(t, err)
			if len(repo.msgs) != 0 {
				t.Fatalf("persisted despite invalid kind: %+v", repo.msgs)
			}
		})
	}
}

func TestSendMessagePublishFailureLoggedNotFatal(t *testing.T) {
	repo := &mockRepo{isParticipant: true}
	svc := newSvc(repo, &mockPub{err: errors.New("kafka down")}, &mockRedis{}, &mockStorage{}, &mockProcessor{})

	m, err := send(context.Background(), svc, "user-1", "conv-1", "hi")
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
	svc := newSvc(repo, &mockPub{}, &mockRedis{}, &mockStorage{}, &mockProcessor{})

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
	svc := newSvc(repo, &mockPub{}, &mockRedis{}, &mockStorage{}, &mockProcessor{})

	_, err := svc.ListMessages(context.Background(), "u1", "conv-1", 50, 0)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("want not_found, got %v", err)
	}
}

func TestRelayTypingPublishesToTypingChannel(t *testing.T) {
	rds := &mockRedis{}
	svc := newSvc(&mockRepo{}, &mockPub{}, rds, &mockStorage{}, &mockProcessor{})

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
	svc := newSvc(repo, &mockPub{}, &mockRedis{}, &mockStorage{}, &mockProcessor{})

	ids, err := svc.ConversationIDs(context.Background(), "u1")
	if err != nil {
		t.Fatalf("ids: %v", err)
	}
	if len(ids) != 3 {
		t.Fatalf("got %d ids, want 3", len(ids))
	}
}

func TestUploadAttachmentSuccess(t *testing.T) {
	repo, _, _, st, svc := newTestSvc()
	repo.isParticipant = true

	att, err := svc.UploadAttachment(context.Background(), "user-1", "conv-1", strings.NewReader("photo"), "image/jpeg")
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if att.ID == "" || att.Type != "image" {
		t.Fatalf("attachment = %+v", att)
	}
	// 3 sizes stored under the chat/{conv}/{attID}/ prefix, keys not URLs.
	if len(st.puts) != 3 {
		t.Fatalf("puts = %v, want 3 sizes", st.puts)
	}
	prefix := "chat/conv-1/" + att.ID + "/"
	for _, name := range []string{"thumb", "web", "hd"} {
		key, ok := att.Keys[name]
		if !ok {
			t.Fatalf("missing key %q: %v", name, att.Keys)
		}
		if !strings.HasPrefix(key, prefix) || !strings.HasSuffix(key, ".webp") {
			t.Fatalf("key %q not under %s", key, prefix)
		}
	}
	if len(repo.createdAttIDs) != 1 {
		t.Fatalf("created attachments = %v, want 1", repo.createdAttIDs)
	}
}

func TestUploadAttachmentNonParticipant(t *testing.T) {
	_, _, _, st, svc := newTestSvc() // isParticipant = false
	_, err := svc.UploadAttachment(context.Background(), "user-1", "conv-1", strings.NewReader("x"), "image/jpeg")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("want not_found, got %v", err)
	}
	if len(st.puts) != 0 {
		t.Fatalf("stored objects for non-participant: %v", st.puts)
	}
}

func TestUploadAttachmentProcessorError(t *testing.T) {
	repo := &mockRepo{isParticipant: true}
	st := &mockStorage{presigned: map[string]string{}}
	svc := newSvc(repo, &mockPub{}, &mockRedis{}, st, &mockProcessor{err: errors.New("ffmpeg died")})

	_, err := svc.UploadAttachment(context.Background(), "user-1", "conv-1", strings.NewReader("x"), "image/jpeg")
	if err == nil {
		t.Fatal("want error, got nil")
	}
	if len(st.puts) != 0 {
		t.Fatalf("stored objects despite transcode failure: %v", st.puts)
	}
	if len(repo.createdAttIDs) != 0 {
		t.Fatalf("attachment row created despite failure: %v", repo.createdAttIDs)
	}
}

func TestSendMessageWithAttachment(t *testing.T) {
	repo, pub, _, _, svc := newTestSvc()
	repo.isParticipant = true
	// Pre-create the attachment like a prior upload would.
	att := &model.Attachment{ID: "att-1", Type: "image", Keys: map[string]string{"thumb": "chat/conv-1/att-1/thumb.webp"}, ContentType: "image/jpeg"}
	_ = repo.CreateAttachment(context.Background(), att, "conv-1")

	m, err := svc.SendMessage(context.Background(), "user-1", "conv-1", "here's the photo", "att-1", "", nil)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if m.Attachment == nil || m.Attachment.ID != "att-1" {
		t.Fatalf("message attachment = %+v", m.Attachment)
	}
	// Kafka event carries the attachment keys.
	if len(pub.events) != 1 || pub.events[0].Attachment == nil || pub.events[0].Attachment.ID != "att-1" {
		t.Fatalf("event = %+v", pub.events)
	}
}

func TestSendMessageForeignAttachment(t *testing.T) {
	repo, _, _, _, svc := newTestSvc()
	repo.isParticipant = true
	// Attachment belongs to another conversation.
	att := &model.Attachment{ID: "att-9", Type: "image", Keys: map[string]string{"thumb": "k"}, ContentType: "image/jpeg"}
	_ = repo.CreateAttachment(context.Background(), att, "conv-OTHER")

	_, err := svc.SendMessage(context.Background(), "user-1", "conv-1", "hi", "att-9", "", nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("want not_found, got %v", err)
	}
}

func TestAttachmentURLPresignsStoredKey(t *testing.T) {
	repo, _, _, _, svc := newTestSvc()
	repo.isParticipant = true
	att := &model.Attachment{ID: "att-1", Type: "image", Keys: map[string]string{"thumb": "chat/conv-1/att-1/thumb.webp"}, ContentType: "image/jpeg"}
	_ = repo.CreateAttachment(context.Background(), att, "conv-1")

	url, err := svc.AttachmentURL(context.Background(), "user-1", "conv-1", "att-1", "thumb")
	if err != nil {
		t.Fatalf("presign: %v", err)
	}
	if !strings.Contains(url, "chat/conv-1/att-1/thumb.webp") {
		t.Fatalf("url = %q, want the stored key presigned", url)
	}
}

func TestAttachmentURLUnknownSize(t *testing.T) {
	repo, _, _, _, svc := newTestSvc()
	repo.isParticipant = true
	att := &model.Attachment{ID: "att-1", Type: "image", Keys: map[string]string{"thumb": "k"}, ContentType: "image/jpeg"}
	_ = repo.CreateAttachment(context.Background(), att, "conv-1")

	_, err := svc.AttachmentURL(context.Background(), "user-1", "conv-1", "att-1", "nope")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("want invalid_input, got %v", err)
	}
}

func TestAttachmentURLNonParticipant(t *testing.T) {
	_, _, _, _, svc := newTestSvc() // isParticipant = false
	_, err := svc.AttachmentURL(context.Background(), "user-1", "conv-1", "att-1", "thumb")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("want not_found, got %v", err)
	}
}

func TestAttachmentBytesStreamsStoredObject(t *testing.T) {
	repo, _, _, st, svc := newTestSvc()
	repo.isParticipant = true
	key := "chat/conv-1/att-1/thumb.webp"
	att := &model.Attachment{ID: "att-1", Type: "image", Keys: map[string]string{"thumb": key}, ContentType: "image/webp"}
	_ = repo.CreateAttachment(context.Background(), att, "conv-1")
	st.get = map[string][]byte{key: []byte("WEBPBYTES")}

	body, ct, err := svc.AttachmentBytes(context.Background(), "user-1", "conv-1", "att-1", "thumb")
	if err != nil {
		t.Fatalf("bytes: %v", err)
	}
	if string(body) != "WEBPBYTES" || ct != "image/webp" {
		t.Fatalf("body=%q ct=%q", body, ct)
	}
}

func TestAttachmentBytesNonParticipant(t *testing.T) {
	_, _, _, _, svc := newTestSvc() // isParticipant = false
	_, _, err := svc.AttachmentBytes(context.Background(), "user-1", "conv-1", "att-1", "thumb")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("want not_found, got %v", err)
	}
}

// TestMarkReadIsForParticipantsOnly: a stranger asking to mark somebody else's
// conversation as read gets a 404 (never a 403 — this service does not confirm
// that a conversation it will not talk about exists), and nothing is written.
func TestMarkReadIsForParticipantsOnly(t *testing.T) {
	repo := &mockRepo{isParticipant: false}
	svc := newSvc(repo, &mockPub{}, &mockRedis{}, &mockStorage{}, nil)

	err := svc.MarkRead(context.Background(), "user-9", "conv-1")
	if !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
	if len(repo.markedRead) != 0 {
		t.Fatalf("wrote a read marker for a non-participant: %v", repo.markedRead)
	}
}

// TestMarkReadRecordsTheCaller: the marker is the CALLER's, on the caller's own
// row, so one person reading a thread cannot clear the other's badge.
func TestMarkReadRecordsTheCaller(t *testing.T) {
	repo := &mockRepo{isParticipant: true}
	svc := newSvc(repo, &mockPub{}, &mockRedis{}, &mockStorage{}, nil)

	if err := svc.MarkRead(context.Background(), "user-9", "conv-1"); err != nil {
		t.Fatalf("mark read: %v", err)
	}
	if len(repo.markedRead) != 1 || repo.markedRead[0] != "conv-1/user-9" {
		t.Fatalf("marked = %v, want the caller's own row", repo.markedRead)
	}
	if repo.markedAt.IsZero() {
		t.Fatal("the marker must carry a timestamp")
	}
}

// TestUnreadSumsThePerConversationCounts: the badge shows one number, and it is
// the sum of what the list shows per row — the two must not disagree.
func TestUnreadSumsThePerConversationCounts(t *testing.T) {
	repo := &mockRepo{unread: map[string]int{"conv-1": 2, "conv-2": 3, "conv-3": 0}}
	svc := newSvc(repo, &mockPub{}, &mockRedis{}, &mockStorage{}, nil)

	total, err := svc.Unread(context.Background(), "user-9")
	if err != nil {
		t.Fatalf("unread: %v", err)
	}
	if total.Total != 5 {
		t.Fatalf("total = %d, want 5", total.Total)
	}
	if total.ByConversation["conv-3"] != 0 || len(total.ByConversation) != 3 {
		t.Fatalf("breakdown = %v, want every conversation present", total.ByConversation)
	}
}

// TestListConversationsCarriesTheUnreadCount: the messages page must not need a
// second request to draw its list.
func TestListConversationsCarriesTheUnreadCount(t *testing.T) {
	repo := &mockRepo{
		convs:  []*model.Conversation{{ID: "conv-1", BuyerID: "user-9", SellerID: "user-1"}},
		unread: map[string]int{"conv-1": 4},
	}
	svc := newSvc(repo, &mockPub{}, &mockRedis{}, &mockStorage{}, nil)

	list, err := svc.ListConversations(context.Background(), "user-9", 0, nil, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || list[0].UnreadCount != 4 {
		t.Fatalf("list = %+v, want unread_count 4", list)
	}
}

// TestListConversationsBatchesItsReads: one page, one query for the counts and
// one for the last messages — the shape that replaced a lookup per conversation.
func TestListConversationsBatchesItsReads(t *testing.T) {
	repo := &mockRepo{
		convs: []*model.Conversation{
			{ID: "conv-1", BuyerID: "user-9", SellerID: "user-1"},
			{ID: "conv-2", BuyerID: "user-9", SellerID: "user-2"},
		},
		msgs: []*model.Message{
			{ID: "m-1", ConversationID: "conv-1", Text: "stara", CreatedAt: time.Now().Add(-time.Hour)},
			{ID: "m-2", ConversationID: "conv-1", Text: "nova", CreatedAt: time.Now()},
			{ID: "m-3", ConversationID: "conv-2", Text: "jedina", CreatedAt: time.Now()},
		},
		unread: map[string]int{"conv-1": 2},
	}
	svc := newSvc(repo, &mockPub{}, &mockRedis{}, &mockStorage{}, nil)

	list, err := svc.ListConversations(context.Background(), "user-9", 0, nil, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d summaries, want 2", len(list))
	}
	// The default page size is applied by the SERVICE, so a client that asks for
	// nothing cannot drag a whole history through the gateway.
	if repo.gotConvLimit != 50 {
		t.Fatalf("limit = %d, want the default 50", repo.gotConvLimit)
	}
	if len(repo.gotLastMessageIDs) != 2 {
		t.Fatalf("last messages asked for %v, want both conversations in one call", repo.gotLastMessageIDs)
	}
	if list[0].LastMessage == nil || list[0].LastMessage.Text != "nova" {
		t.Fatalf("conv-1 last message = %+v, want the newest", list[0].LastMessage)
	}
	if list[0].UnreadCount != 2 || list[1].UnreadCount != 0 {
		t.Fatalf("unread counts = %d/%d, want 2/0", list[0].UnreadCount, list[1].UnreadCount)
	}

	// An unreasonable page request is not honoured at all: it falls back to the
	// default rather than being clamped to the ceiling, which is what the public
	// listing browse does with ?limit= too. One rule for both reads, and a client
	// cannot ask for "everything" by asking for a big number.
	if _, err := svc.ListConversations(context.Background(), "user-9", 5000, nil, ""); err != nil {
		t.Fatalf("list: %v", err)
	}
	if repo.gotConvLimit != 50 {
		t.Fatalf("limit = %d, want the default page for an unreasonable request", repo.gotConvLimit)
	}
	// The ceiling itself IS honoured.
	if _, err := svc.ListConversations(context.Background(), "user-9", 200, nil, ""); err != nil {
		t.Fatalf("list: %v", err)
	}
	if repo.gotConvLimit != 200 {
		t.Fatalf("limit = %d, want 200", repo.gotConvLimit)
	}
}

// TestSendingNeedsAConfirmedAddress is the gate on writing to a stranger, and it
// asserts the CODE rather than the sentence: the web client reads
// `email_unverified` to decide that this refusal has a move (trade the access
// token in and try once more, because the claim lives in the token). Matching on
// the Croatian message would break the first time somebody rewords it.
func TestSendingNeedsAConfirmedAddress(t *testing.T) {
	svc := newSvc(&mockRepo{isParticipant: true}, &mockPub{}, &mockRedis{}, &mockStorage{}, &mockProcessor{})

	// An identity that has not confirmed its address: the same request a signed-in
	// person makes, with `ev` false.
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	ctx := sharedauth.WithUser(req, &sharedauth.User{
		ID: "user-1", Role: sharedauth.RoleUser, AccountType: sharedauth.AccountTypePerson, EmailVerified: false,
	}).Context()

	_, err := svc.SendMessage(ctx, "user-1", "conv-1", "hello", "", "", nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("want an AppError, got %v", err)
	}
	if appErr.Code != sharederrors.ErrCodeEmailUnverified {
		t.Fatalf("code = %q, want %q — the client retries on that code", appErr.Code, sharederrors.ErrCodeEmailUnverified)
	}
	if appErr.HTTPStatus() != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", appErr.HTTPStatus())
	}

	// The same call with the claim set goes through: the gate is the claim, not
	// the endpoint.
	verified := sharedauth.WithUser(httptest.NewRequest(http.MethodPost, "/", nil), &sharedauth.User{
		ID: "user-1", Role: sharedauth.RoleUser, AccountType: sharedauth.AccountTypePerson, EmailVerified: true,
	}).Context()
	if _, err := svc.SendMessage(verified, "user-1", "conv-1", "hello", "", "", nil); err != nil {
		t.Fatalf("a confirmed address must be able to send: %v", err)
	}
}
