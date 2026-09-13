package model_test

import (
	"encoding/json"
	"testing"

	"github.com/fv-fer/emptio/services/messaging-service/internal/model"
)

func TestConversationJSON(t *testing.T) {
	c := model.Conversation{ID: "c1", ListingID: "l1", BuyerID: "u1", SellerID: "u2"}
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back model.Conversation
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.ID != "c1" || back.ListingID != "l1" || back.BuyerID != "u1" || back.SellerID != "u2" {
		t.Fatalf("round-trip mismatch: %+v", back)
	}
}

func TestMessageJSON(t *testing.T) {
	m := model.Message{ID: "m1", ConversationID: "c1", SenderID: "u1", Text: "hi"}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back model.Message
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.Text != "hi" || back.SenderID != "u1" {
		t.Fatalf("round-trip mismatch: %+v", back)
	}
}

// The chat decides whether to draw a "confirm this sale" button from these two
// fields, and the listing id must stay out of the payload of ordinary
// messages.
func TestMessageKindJSON(t *testing.T) {
	listing := "l1"
	confirm := model.Message{ID: "m1", ConversationID: "c1", SenderID: "u1", Text: "confirm", Kind: model.MessageKindSaleConfirmation, ListingID: &listing}
	b, err := json.Marshal(confirm)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if fields["kind"] != model.MessageKindSaleConfirmation || fields["listing_id"] != "l1" {
		t.Fatalf("payload = %v, want kind + listing_id", fields)
	}

	plain := model.Message{ID: "m2", ConversationID: "c1", SenderID: "u1", Text: "hi", Kind: model.MessageKindText}
	b, err = json.Marshal(plain)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// A fresh map: decoding into the one above would keep the first message's
	// keys and hide an unwanted listing_id.
	var plainFields map[string]any
	if err := json.Unmarshal(b, &plainFields); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if plainFields["kind"] != model.MessageKindText {
		t.Fatalf("kind = %v, want text", plainFields["kind"])
	}
	if _, ok := plainFields["listing_id"]; ok {
		t.Fatalf("ordinary message carries listing_id: %v", plainFields)
	}
}
