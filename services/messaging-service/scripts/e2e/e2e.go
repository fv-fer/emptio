// E2E Phase 4 check: full chat flow through the gateway with two WebSocket
// clients. Not a unit test — run manually against a live stack:
//
//	go run ./e2e.go
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/coder/websocket"
)

const base = "http://localhost:8080"

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 1. Register Ann (buyer) + Bob (seller).
	annTok := register(ctx, "ann"+ts()+"@e2e.dev", "secret123", "Ann")
	bobTok := register(ctx, "bob"+ts()+"@e2e.dev", "secret123", "Bob")
	bobID := me(ctx, bobTok)

	// 2. Bob creates a listing (cars category, zagreb location).
	listingID := createListing(ctx, bobTok)

	// 3. Ann starts a conversation with Bob on the listing.
	convID := createConversation(ctx, annTok, listingID, bobID)

	// 4. Both connect to the WS endpoint with their tokens.
	annWS := dialWS(ctx, annTok)
	bobWS := dialWS(ctx, bobTok)
	defer annWS.Close(websocket.StatusNormalClosure, "")
	defer bobWS.Close(websocket.StatusNormalClosure, "")

	// 5. Ann sends a message over the socket; Bob must receive it.
	sendFrame(annWS, map[string]any{"type": "message", "conversation_id": convID, "text": "hi bob"})
	got := readFrame(bobWS, 5*time.Second)
	if got == nil {
		fatal("bob received nothing within 5s")
	}
	var msg frame
	_ = json.Unmarshal(got, &msg)
	if msg.Type != "message" || msg.Text != "hi bob" || msg.ConversationID != convID {
		fatal(fmt.Sprintf("bob got unexpected frame: %s", got))
	}
	fmt.Println("PASS: message relayed ann->bob over WS")

	// 6. Ann sends a typing indicator; Bob must receive it.
	sendFrame(annWS, map[string]any{"type": "typing", "conversation_id": convID})
	got = readFrame(bobWS, 5*time.Second)
	if got == nil {
		fatal("bob received no typing frame")
	}
	_ = json.Unmarshal(got, &msg)
	if msg.Type != "typing" {
		fatal(fmt.Sprintf("bob got %s, want typing", got))
	}
	fmt.Println("PASS: typing indicator relayed")

	// 7. REST history: Ann lists messages.
	msgs := listMessages(ctx, annTok, convID)
	if len(msgs) != 1 || msgs[0].Text != "hi bob" {
		fatal(fmt.Sprintf("history = %+v, want 1 message", msgs))
	}
	fmt.Println("PASS: message persisted, REST history correct")

	fmt.Println("PHASE 4 E2E OK")
}

type frame struct {
	Type           string `json:"type"`
	Text           string `json:"text"`
	ConversationID string `json:"conversation_id"`
}

func ts() string { return fmt.Sprintf("%d", time.Now().UnixNano()%1e9) }

func register(ctx context.Context, email, pass, name string) string {
	body := fmt.Sprintf(`{"email":%q,"password":%q,"name":%q}`, email, pass, name)
	var resp struct {
		Tokens struct {
			AccessToken string `json:"access_token"`
		} `json:"tokens"`
	}
	doJSON(ctx, http.MethodPost, "/api/v1/auth/register", body, "", &resp)
	if resp.Tokens.AccessToken == "" {
		fatal("register returned no access_token")
	}
	return resp.Tokens.AccessToken
}

func me(ctx context.Context, token string) string {
	var resp struct {
		ID string `json:"id"`
	}
	doJSON(ctx, http.MethodGet, "/api/v1/auth/me", "", token, &resp)
	if resp.ID == "" {
		fatal("me returned no id")
	}
	return resp.ID
}

func createListing(ctx context.Context, token string) string {
	body := `{"title":"E2E bike","description":"test","price_cents":50000,"category_id":"cars","location_id":"zagreb","attributes":{"mileage_km":"10000","fuel":"petrol"}}`
	var resp struct {
		ID string `json:"id"`
	}
	doJSON(ctx, http.MethodPost, "/api/v1/listings", body, token, &resp)
	if resp.ID == "" {
		fatal("create listing returned no id")
	}
	return resp.ID
}

func createConversation(ctx context.Context, annTok, listingID, sellerID string) string {
	body := fmt.Sprintf(`{"listing_id":%q,"seller_id":%q}`, listingID, sellerID)
	var resp struct {
		ID string `json:"id"`
	}
	doJSON(ctx, http.MethodPost, "/api/v1/conversations", body, annTok, &resp)
	if resp.ID == "" {
		fatal("create conversation returned no id")
	}
	return resp.ID
}

func dialWS(ctx context.Context, token string) *websocket.Conn {
	u := "ws://localhost:8080/api/v1/ws?token=" + token
	c, _, err := websocket.Dial(ctx, u, nil)
	if err != nil {
		fatal("ws dial: " + err.Error())
	}
	return c
}

func sendFrame(c *websocket.Conn, v any) {
	b, _ := json.Marshal(v)
	if err := c.Write(context.Background(), websocket.MessageText, b); err != nil {
		fatal("ws write: " + err.Error())
	}
}

func readFrame(c *websocket.Conn, timeout time.Duration) []byte {
	type result struct {
		data []byte
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		_, data, err := c.Read(context.Background())
		ch <- result{data, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			fatal("ws read: " + r.err.Error())
		}
		return r.data
	case <-time.After(timeout):
		return nil
	}
}

func listMessages(ctx context.Context, token, convID string) []frame {
	var resp []frame
	doJSON(ctx, http.MethodGet, "/api/v1/conversations/"+convID+"/messages", "", token, &resp)
	return resp
}

func doJSON(ctx context.Context, method, path, body, token string, out any) {
	var rd io.Reader
	if body != "" {
		rd = bytes.NewReader([]byte(body))
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rd)
	if err != nil {
		fatal("request: " + err.Error())
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fatal(method + " " + path + ": " + err.Error())
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		fatal(fmt.Sprintf("%s %s -> %d: %s", method, path, resp.StatusCode, raw))
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			fatal(method + " " + path + ": decode " + err.Error())
		}
	}
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "FAIL:", msg)
	os.Exit(1)
}
