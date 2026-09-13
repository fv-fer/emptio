package repository_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/messaging-service/internal/model"
	"github.com/fv-fer/emptio/services/messaging-service/internal/repository"
	"github.com/jackc/pgx/v5/pgxpool"
)

func testDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	return dsn
}

func newTestRepo(t *testing.T) *repository.PostgresRepository {
	t.Helper()
	ctx := context.Background()
	repo, err := repository.NewPostgresRepository(ctx, testDSN(t))
	if err != nil {
		t.Fatalf("new repo: %v", err)
	}
	t.Cleanup(repo.Close)
	cleanPool(t)
	return repo
}

// cleanPool removes rows created by previous tests in this package. Test ids
// carry a "test-" prefix so they never collide with real data.
func cleanPool(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testDSN(t))
	if err != nil {
		t.Fatalf("clean pool: %v", err)
	}
	defer pool.Close()
	_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id LIKE 'test-conv-%'`)
	_, _ = pool.Exec(ctx, `DELETE FROM attachments WHERE conversation_id LIKE 'test-conv-%'`)
	_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id LIKE 'test-conv-%'`)
}

func TestCreateAndGetConversation(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	c := &model.Conversation{
		ID:        "test-conv-1",
		ListingID: "test-listing-1",
		BuyerID:   "test-buyer-1",
		SellerID:  "test-seller-1",
		CreatedAt: time.Now().UTC(),
	}
	if err := repo.CreateConversation(ctx, c); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := repo.GetConversation(ctx, c.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got == nil {
		t.Fatal("conversation not found")
	}
	if got.ListingID != "test-listing-1" || got.BuyerID != "test-buyer-1" || got.SellerID != "test-seller-1" {
		t.Fatalf("got %+v", got)
	}
}

func TestCreateConversationDuplicate(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	c := &model.Conversation{ID: "test-conv-dup", ListingID: "test-listing-dup", BuyerID: "test-buyer-dup", SellerID: "test-seller-dup", CreatedAt: time.Now().UTC()}
	if err := repo.CreateConversation(ctx, c); err != nil {
		t.Fatalf("create: %v", err)
	}
	dup := &model.Conversation{ID: "test-conv-dup2", ListingID: "test-listing-dup", BuyerID: "test-buyer-dup", SellerID: "test-seller-dup2", CreatedAt: time.Now().UTC()}
	err := repo.CreateConversation(ctx, dup)
	if err == nil {
		t.Fatal("expected conflict error")
	}
	if !errors.Is(err, sharederrors.ErrConflict) {
		t.Fatalf("want ErrConflict, got %v", err)
	}
}

func TestListConversationsAndMessages(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	c1 := &model.Conversation{ID: "test-conv-list1", ListingID: "l1", BuyerID: "test-buyer-list", SellerID: "seller-a", CreatedAt: time.Now().UTC()}
	c2 := &model.Conversation{ID: "test-conv-list2", ListingID: "l2", BuyerID: "buyer-x", SellerID: "test-buyer-list", CreatedAt: time.Now().UTC()}
	_ = repo.CreateConversation(ctx, c1)
	_ = repo.CreateConversation(ctx, c2)

	list, err := repo.ListConversations(ctx, "test-buyer-list")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d conversations, want 2", len(list))
	}

	m := &model.Message{ID: "test-msg-1", ConversationID: c1.ID, SenderID: "test-buyer-list", Text: "hello", CreatedAt: time.Now().UTC()}
	if err := repo.CreateMessage(ctx, m); err != nil {
		t.Fatalf("create message: %v", err)
	}
	last, err := repo.LastMessage(ctx, c1.ID)
	if err != nil {
		t.Fatalf("last message: %v", err)
	}
	if last == nil || last.Text != "hello" {
		t.Fatalf("last = %+v", last)
	}
	msgs, err := repo.ListMessages(ctx, c1.ID, 10, 0)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	if len(msgs) != 1 || msgs[0].SenderID != "test-buyer-list" {
		t.Fatalf("messages = %+v", msgs)
	}
}

func TestIsParticipant(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	c := &model.Conversation{ID: "test-conv-part", ListingID: "l1", BuyerID: "test-buyer-part", SellerID: "test-seller-part", CreatedAt: time.Now().UTC()}
	_ = repo.CreateConversation(ctx, c)

	ok, err := repo.IsParticipant(ctx, c.ID, "test-buyer-part")
	if err != nil || !ok {
		t.Fatalf("buyer participant: ok=%v err=%v", ok, err)
	}
	ok, err = repo.IsParticipant(ctx, c.ID, "test-seller-part")
	if err != nil || !ok {
		t.Fatalf("seller participant: ok=%v err=%v", ok, err)
	}
	ok, err = repo.IsParticipant(ctx, c.ID, "stranger")
	if err != nil {
		t.Fatalf("stranger err: %v", err)
	}
	if ok {
		t.Fatal("stranger must not be a participant")
	}
	ok, err = repo.IsParticipant(ctx, "missing", "test-buyer-part")
	if err != nil || ok {
		t.Fatalf("missing conv: ok=%v err=%v", ok, err)
	}
}

func TestAttachmentCRUDAndOwnership(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	c := &model.Conversation{ID: "test-conv-att", ListingID: "l1", BuyerID: "test-buyer-att", SellerID: "test-seller-att", CreatedAt: time.Now().UTC()}
	if err := repo.CreateConversation(ctx, c); err != nil {
		t.Fatalf("create conversation: %v", err)
	}

	att := &model.Attachment{
		ID:          "test-att-1",
		Type:        "image",
		Keys:        map[string]string{"thumb": "chat/test-conv-att/test-att-1/thumb.webp", "web": "chat/test-conv-att/test-att-1/web.webp"},
		ContentType: "image/jpeg",
	}
	if err := repo.CreateAttachment(ctx, att, c.ID); err != nil {
		t.Fatalf("create attachment: %v", err)
	}
	got, err := repo.GetAttachment(ctx, att.ID)
	if err != nil || got == nil {
		t.Fatalf("get attachment: got=%+v err=%v", got, err)
	}
	if got.Type != "image" || len(got.Keys) != 2 || got.Keys["thumb"] != att.Keys["thumb"] {
		t.Fatalf("attachment round-trip = %+v", got)
	}

	owns, err := repo.IsAttachmentInConversation(ctx, att.ID, c.ID)
	if err != nil || !owns {
		t.Fatalf("own conversation: owns=%v err=%v", owns, err)
	}
	owns, err = repo.IsAttachmentInConversation(ctx, att.ID, "other-conv")
	if err != nil || owns {
		t.Fatalf("foreign conversation: owns=%v err=%v", owns, err)
	}
}

func TestMessageWithAttachmentRoundTrip(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	c := &model.Conversation{ID: "test-conv-attmsg", ListingID: "l1", BuyerID: "test-buyer-attmsg", SellerID: "test-seller-attmsg", CreatedAt: time.Now().UTC()}
	if err := repo.CreateConversation(ctx, c); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	att := &model.Attachment{
		ID:          "test-att-2",
		Type:        "image",
		Keys:        map[string]string{"thumb": "chat/test-conv-attmsg/test-att-2/thumb.webp"},
		ContentType: "image/jpeg",
	}
	if err := repo.CreateAttachment(ctx, att, c.ID); err != nil {
		t.Fatalf("create attachment: %v", err)
	}

	msg := &model.Message{
		ID:             "test-msg-att",
		ConversationID: c.ID,
		SenderID:       "test-buyer-attmsg",
		Text:           "photo",
		Attachment:     att,
		CreatedAt:      time.Now().UTC(),
	}
	if err := repo.CreateMessage(ctx, msg); err != nil {
		t.Fatalf("create message: %v", err)
	}
	list, err := repo.ListMessages(ctx, c.ID, 10, 0)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("got %d messages, want 1", len(list))
	}
	if list[0].Attachment == nil || list[0].Attachment.ID != "test-att-2" {
		t.Fatalf("message attachment = %+v", list[0].Attachment)
	}
	if list[0].Attachment.Keys["thumb"] != "chat/test-conv-attmsg/test-att-2/thumb.webp" {
		t.Fatalf("attachment keys = %+v", list[0].Attachment.Keys)
	}

	// A message without an attachment stays nil.
	plain := &model.Message{ID: "test-msg-plain", ConversationID: c.ID, SenderID: "test-buyer-attmsg", Text: "hi", CreatedAt: time.Now().UTC()}
	if err := repo.CreateMessage(ctx, plain); err != nil {
		t.Fatalf("create plain message: %v", err)
	}
	last, err := repo.LastMessage(ctx, c.ID)
	if err != nil || last == nil {
		t.Fatalf("last message: %+v err=%v", last, err)
	}
	if last.Attachment != nil {
		t.Fatalf("plain message attachment = %+v, want nil", last.Attachment)
	}
}

// listingPtr builds the nullable listing_id a sale-confirmation message
// carries.
func listingPtr(s string) *string { return &s }

// The sale-confirmation marker is what the chat draws its "confirm" button
// from, so it has to survive every read path — the thread history and the
// conversation list's last message — not just the INSERT.
func TestMessageKindRoundTrip(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	c := &model.Conversation{ID: "test-conv-kind", ListingID: "test-listing-kind", BuyerID: "test-buyer-kind", SellerID: "test-seller-kind", CreatedAt: time.Now().UTC()}
	if err := repo.CreateConversation(ctx, c); err != nil {
		t.Fatalf("create conversation: %v", err)
	}

	// An ordinary message: no kind set, which is what every row written before
	// the column existed looks like.
	plain := &model.Message{ID: "test-msg-kind-plain", ConversationID: c.ID, SenderID: "test-buyer-kind", Text: "hi", CreatedAt: time.Now().UTC().Add(-time.Minute)}
	if err := repo.CreateMessage(ctx, plain); err != nil {
		t.Fatalf("create plain message: %v", err)
	}
	confirm := &model.Message{
		ID:             "test-msg-kind-confirm",
		ConversationID: c.ID,
		SenderID:       "test-seller-kind",
		Text:           "potvrdite kupnju",
		Kind:           model.MessageKindSaleConfirmation,
		ListingID:      listingPtr("test-listing-kind"),
		CreatedAt:      time.Now().UTC(),
	}
	if err := repo.CreateMessage(ctx, confirm); err != nil {
		t.Fatalf("create sale confirmation: %v", err)
	}

	list, err := repo.ListMessages(ctx, c.ID, 10, 0)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d messages, want 2", len(list))
	}
	if list[0].Kind != model.MessageKindText || list[0].ListingID != nil {
		t.Fatalf("plain message = %+v, want kind text and no listing", list[0])
	}
	if list[1].Kind != model.MessageKindSaleConfirmation {
		t.Fatalf("kind = %q, want sale_confirmation", list[1].Kind)
	}
	if list[1].ListingID == nil || *list[1].ListingID != "test-listing-kind" {
		t.Fatalf("listing_id = %v, want test-listing-kind", list[1].ListingID)
	}

	// LastMessage feeds GET /conversations and reads its own SELECT.
	last, err := repo.LastMessage(ctx, c.ID)
	if err != nil || last == nil {
		t.Fatalf("last message: %+v err=%v", last, err)
	}
	if last.Kind != model.MessageKindSaleConfirmation || last.ListingID == nil || *last.ListingID != "test-listing-kind" {
		t.Fatalf("last message = %+v, want the marker", last)
	}
	if last.Attachment != nil {
		t.Fatalf("last message attachment = %+v, want nil", last.Attachment)
	}
}
