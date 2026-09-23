package repository_test

import (
	"context"
	"errors"
	"fmt"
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
// testPool is a second connection for the tests that seed rows directly (bulk
// fixtures are SQL's job, not the repository's) or read raw columns back.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), testDSN(t))
	if err != nil {
		t.Fatalf("test pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func cleanPool(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testDSN(t))
	if err != nil {
		t.Fatalf("clean pool: %v", err)
	}
	defer pool.Close()
	_, _ = pool.Exec(ctx, `DELETE FROM conversation_reads WHERE conversation_id LIKE 'test-conv-%'`)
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

// mkConv creates a conversation plus one message from each side and returns the
// ids, so an unread test has something to not-read.
func mkConv(t *testing.T, repo *repository.PostgresRepository, id, buyer, seller string) {
	t.Helper()
	ctx := context.Background()
	if err := repo.CreateConversation(ctx, &model.Conversation{
		ID: id, ListingID: "test-lst-" + id, BuyerID: buyer, SellerID: seller, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	// Both messages are in the PAST: a fixture written a second into the future
	// would be "newer" than any read marker and the test would fail for a reason
	// that has nothing to do with the query.
	for i, who := range []string{buyer, seller} {
		if err := repo.CreateMessage(ctx, &model.Message{
			ID: id + "-m" + string(rune('a'+i)), ConversationID: id, SenderID: who,
			Text: "hi", Kind: model.MessageKindText,
			CreatedAt: time.Now().UTC().Add(time.Duration(i-2) * time.Second),
		}); err != nil {
			t.Fatalf("create message: %v", err)
		}
	}
}

// TestUnreadCountsAndTheMonotonicMarker is the whole feature in one place: what
// counts as unread, that the marker is per person, and that it never moves
// backwards.
func TestUnreadCountsAndTheMonotonicMarker(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	const id, buyer, seller = "test-conv-unread", "user-buyer", "user-seller"
	mkConv(t, repo, id, buyer, seller)

	// Nobody has read anything: each side sees exactly the OTHER person's one
	// message, and never their own.
	counts, err := repo.UnreadCounts(ctx, buyer)
	if err != nil {
		t.Fatalf("unread: %v", err)
	}
	if counts[id] != 1 {
		t.Fatalf("buyer unread = %d, want 1 (the seller's message only)", counts[id])
	}
	counts, err = repo.UnreadCounts(ctx, seller)
	if err != nil {
		t.Fatalf("unread: %v", err)
	}
	if counts[id] != 1 {
		t.Fatalf("seller unread = %d, want 1 (the buyer's message only)", counts[id])
	}

	// The buyer reads: their own count goes to zero, the seller's does not move.
	if err := repo.MarkRead(ctx, id, buyer, time.Now().UTC()); err != nil {
		t.Fatalf("mark read: %v", err)
	}
	if counts, _ = repo.UnreadCounts(ctx, buyer); counts[id] != 0 {
		t.Fatalf("buyer unread after reading = %d, want 0", counts[id])
	}
	if counts, _ = repo.UnreadCounts(ctx, seller); counts[id] != 1 {
		t.Fatalf("the seller's badge moved when the buyer read: %d", counts[id])
	}

	// A message written afterwards is unread again for the buyer...
	if err := repo.CreateMessage(ctx, &model.Message{
		ID: id + "-m2", ConversationID: id, SenderID: seller, Text: "still there?",
		Kind: model.MessageKindText, CreatedAt: time.Now().UTC().Add(time.Minute),
	}); err != nil {
		t.Fatalf("create message: %v", err)
	}
	if counts, _ = repo.UnreadCounts(ctx, buyer); counts[id] != 1 {
		t.Fatalf("buyer unread after a new message = %d, want 1", counts[id])
	}

	// ...and marking read with an OLDER instant must not un-read it: the marker
	// only ever moves forward, which is what makes a retry or a racing call safe.
	if err := repo.MarkRead(ctx, id, buyer, time.Now().UTC().Add(-time.Hour)); err != nil {
		t.Fatalf("mark read (stale): %v", err)
	}
	if counts, _ = repo.UnreadCounts(ctx, buyer); counts[id] != 1 {
		t.Fatalf("a stale mark-read un-read a message: %d", counts[id])
	}
	if err := repo.MarkRead(ctx, id, buyer, time.Now().UTC().Add(time.Minute)); err != nil {
		t.Fatalf("mark read: %v", err)
	}
	if counts, _ = repo.UnreadCounts(ctx, buyer); counts[id] != 0 {
		t.Fatalf("buyer unread = %d, want 0", counts[id])
	}
}

// TestUnreadCountsCoversOnlyMyConversations: the nav badge must not show somebody
// else's conversations, and a conversation nobody wrote in is not "unread".
func TestUnreadCountsCoversOnlyMyConversations(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	mkConv(t, repo, "test-conv-mine", "user-a", "user-b")
	if err := repo.CreateConversation(ctx, &model.Conversation{
		ID: "test-conv-other", ListingID: "test-lst-other", BuyerID: "user-x", SellerID: "user-y",
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("create conversation: %v", err)
	}

	counts, err := repo.UnreadCounts(ctx, "user-a")
	if err != nil {
		t.Fatalf("unread: %v", err)
	}
	if len(counts) != 1 {
		t.Fatalf("counts = %v, want only my own conversation", counts)
	}
	if _, ok := counts["test-conv-other"]; ok {
		t.Fatal("somebody else's conversation leaked into the badge")
	}
}

// TestLastMessagesIsTheNewestPerConversation is the property the batched read has
// to preserve: one row per conversation, and it is the LATEST one. The service
// used to ask once per conversation (N+1 round trips for a screen that opens
// constantly); this is the same answer in one query.
func TestLastMessagesIsTheNewestPerConversation(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	const a, b = "test-conv-last-a", "test-conv-last-b"
	mkConv(t, repo, a, "user-buyer", "user-seller")
	mkConv(t, repo, b, "user-buyer", "user-seller")

	// A second (newer) message in each, plus one conversation with none at all.
	for i, cid := range []string{a, b} {
		if err := repo.CreateMessage(ctx, &model.Message{
			ID: cid + "-newest", ConversationID: cid, SenderID: "user-seller",
			Text: "najnovija", Kind: model.MessageKindText,
			CreatedAt: time.Now().UTC().Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("create: %v", err)
		}
	}
	if err := repo.CreateConversation(ctx, &model.Conversation{
		ID: "test-conv-last-empty", ListingID: "test-lst-empty", BuyerID: "user-buyer",
		SellerID: "user-seller", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("create empty conversation: %v", err)
	}

	got, err := repo.LastMessages(ctx, []string{a, b, "test-conv-last-empty"})
	if err != nil {
		t.Fatalf("last messages: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d entries, want 2 (a conversation nobody wrote in has none)", len(got))
	}
	for _, cid := range []string{a, b} {
		m := got[cid]
		if m == nil {
			t.Fatalf("no last message for %s", cid)
		}
		if m.Text != "najnovija" {
			t.Fatalf("%s last message = %q, want the NEWEST one", cid, m.Text)
		}
	}

	// No ids is an empty answer, not a query with an empty ANY().
	empty, err := repo.LastMessages(ctx, nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("LastMessages(nil) = %v (%v), want empty", empty, err)
	}
}

// TestListConversationsPage: a page per cursor, newest first, and the cursor
// advances past rows that share a created_at (bulk-created ones do — the tiebreak
// on id is what keeps paging from looping or skipping).
func TestListConversationsPage(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	stamp := time.Now().UTC().Truncate(time.Millisecond)
	const buyer = "user-page-buyer"
	var ids []string
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("test-conv-page-%d", i)
		if err := repo.CreateConversation(ctx, &model.Conversation{
			ID: id, ListingID: "test-lst-page-" + id, BuyerID: buyer, SellerID: "user-page-seller",
			// The SAME instant on purpose: a cursor that only compared timestamps
			// would stall here.
			CreatedAt: stamp,
		}); err != nil {
			t.Fatalf("create %d: %v", i, err)
		}
		ids = append(ids, id)
	}

	seen := map[string]bool{}
	var before *time.Time
	var beforeID string
	pages := 0
	for {
		page, err := repo.ListConversationsPage(ctx, buyer, 2, before, beforeID)
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		if len(page) == 0 {
			break
		}
		for _, c := range page {
			if seen[c.ID] {
				t.Fatalf("conversation %s returned twice", c.ID)
			}
			seen[c.ID] = true
		}
		last := page[len(page)-1]
		before, beforeID = &last.CreatedAt, last.ID
		pages++
		if pages > 20 {
			t.Fatal("paging did not terminate")
		}
	}
	for _, id := range ids {
		if !seen[id] {
			t.Fatalf("conversation %s never came back from any page", id)
		}
	}

	// limit <= 0 means "all of them", which is what the WebSocket fan-out needs.
	all, err := repo.ListConversationsPage(ctx, buyer, 0, nil, "")
	if err != nil {
		t.Fatalf("all: %v", err)
	}
	if len(all) < len(ids) {
		t.Fatalf("unpaged read returned %d, want at least the %d fixtures", len(all), len(ids))
	}
}

// TestUnreadCountsAtScale is the check the plan asked for and the first pass
// skipped: the unread count is what the nav badge polls on EVERY page, so it has
// to be cheap on a database that has been used for a while, not only on a fixture
// of two rows.
//
// The fixture is deliberately the shape the plan named — 200 conversations and
// 5 000 messages for one person — built in two statements with generate_series
// rather than a loop, and the test asserts the ANSWER is right (a fast query that
// counts wrongly is worse than a slow one) inside a budget so generous that only a
// plan regression can trip it.
func TestUnreadCountsAtScale(t *testing.T) {
	repo := newTestRepo(t)
	pool := testPool(t)
	ctx := context.Background()
	const (
		buyer  = "test-scale-buyer"
		seller = "test-scale-seller"
		convs  = 200
		perC   = 25 // 5 000 messages
	)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM conversation_reads WHERE user_id = $1`, buyer)
		_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id LIKE 'test-scale-conv-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id LIKE 'test-scale-conv-%'`)
	})
	if _, err := pool.Exec(ctx, `
		INSERT INTO conversations (id, listing_id, buyer_id, seller_id, created_at)
		SELECT 'test-scale-conv-' || g, 'test-scale-lst-' || g, $1, $2, NOW() - (g || ' minutes')::interval
		  FROM generate_series(1, $3) g`, buyer, seller, convs); err != nil {
		t.Fatalf("seed conversations: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (id, conversation_id, sender_id, text, kind, created_at)
		SELECT 'test-scale-msg-' || g || '-' || i, 'test-scale-conv-' || g, $1, 'hi', 'text',
		       NOW() - (g || ' minutes')::interval + (i || ' seconds')::interval
		  FROM generate_series(1, $2) g, generate_series(1, $3) i`, seller, convs, perC); err != nil {
		t.Fatalf("seed messages: %v", err)
	}

	// One conversation is read up to its newest message: exactly one turns to 0.
	if _, err := pool.Exec(ctx, `
		INSERT INTO conversation_reads (conversation_id, user_id, last_read_at)
		VALUES ('test-scale-conv-1', $1, NOW())`, buyer); err != nil {
		t.Fatalf("seed read marker: %v", err)
	}

	start := time.Now()
	counts, err := repo.UnreadCounts(ctx, buyer)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("unread counts: %v", err)
	}
	if len(counts) != convs {
		t.Fatalf("counts cover %d conversations, want %d", len(counts), convs)
	}
	total := 0
	for id, n := range counts {
		total += n
		if id == "test-scale-conv-1" && n != 0 {
			t.Fatalf("the conversation that was read counts %d, want 0", n)
		}
		if id != "test-scale-conv-1" && n != perC {
			t.Fatalf("%s counts %d, want %d", id, n, perC)
		}
	}
	if want := (convs - 1) * perC; total != want {
		t.Fatalf("total = %d, want %d", total, want)
	}

	// The plan's budget: this is one indexed query over the caller's own
	// conversations. A second is a hundred times what it needs, and only a plan
	// regression (a sequential scan of messages, say) can reach it.
	if elapsed > time.Second {
		t.Fatalf("the unread count took %v at %d conversations / %d messages — check the plan", elapsed, convs, convs*perC)
	}
	t.Logf("unread counts over %d conversations / %d messages: %v", convs, convs*perC, elapsed)
}
