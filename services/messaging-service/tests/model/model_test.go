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
