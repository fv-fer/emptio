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
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/fv-fer/emptio/services/messaging-service/internal/model"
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

	// 8. Ann uploads a photo into the conversation, then sends a message
	//    referencing it; Bob must receive the attachment keys over WS.
	attID := uploadAttachment(ctx, annTok, convID, "testdata/photo.jpg")
	sendFrame(annWS, map[string]any{
		"type": "message", "conversation_id": convID, "text": "here's the photo", "attachment_id": attID,
	})
	got = readFrame(bobWS, 5*time.Second)
	if got == nil {
		fatal("bob received no attachment frame")
	}
	_ = json.Unmarshal(got, &msg)
	if msg.Type != "message" || msg.Text != "here's the photo" || msg.Attachment == nil || msg.Attachment.ID != attID {
		fatal(fmt.Sprintf("bob got unexpected attachment frame: %s", got))
	}
	if !strings.HasPrefix(msg.Attachment.Keys["thumb"], "chat/"+convID+"/") {
		fatal(fmt.Sprintf("attachment keys not chat-scoped: %+v", msg.Attachment.Keys))
	}
	fmt.Println("PASS: photo uploaded, keys relayed ann->bob over WS")

	// 9. Bob presigns the thumb on demand (keys stored, URLs minted on GET).
	url := attachmentURL(ctx, bobTok, convID, attID, "thumb")
	if !strings.HasPrefix(url, "http") {
		fatal(fmt.Sprintf("presigned url = %q", url))
	}
	fmt.Println("PASS: attachment presigned on demand")

	// 10. History still carries the keys after a fresh read (durable).
	msgs = listMessages(ctx, annTok, convID)
	if len(msgs) != 2 || msgs[1].Attachment == nil || msgs[1].Attachment.ID != attID {
		fatal(fmt.Sprintf("history attachment = %+v (len %d)", msgs, len(msgs)))
	}
	fmt.Println("PASS: attachment keys durable in history")

	fmt.Println("PHASE 4 E2E OK (with attachments)")
}

type frame struct {
	Type           string            `json:"type"`
	Text           string            `json:"text"`
	ConversationID string            `json:"conversation_id"`
	Attachment     *model.Attachment `json:"attachment,omitempty"`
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
	body := `{"title":"E2E bike","description":"test","price_cents":50000,"category_id":"cars","location_id":"zagreb","attributes":{"brand":"Test","mileage_km":"10000","fuel":"Benzin","body_type":"Karavan"}}`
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

// uploadAttachment POSTs a multipart file to the conversation and returns the
// attachment id (keys are stored server-side, never sent back as URLs).
func uploadAttachment(ctx context.Context, token, convID, filePath string) string {
	f, err := os.Open(filePath)
	if err != nil {
		fatal("open testdata: " + err.Error())
	}
	defer f.Close()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filepath.Base(filePath))
	if err != nil {
		fatal("form file: " + err.Error())
	}
	if _, err := io.Copy(fw, f); err != nil {
		fatal("copy form: " + err.Error())
	}
	if err := mw.Close(); err != nil {
		fatal("close multipart: " + err.Error())
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v1/conversations/"+convID+"/attachments", &buf)
	if err != nil {
		fatal("upload req: " + err.Error())
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fatal("upload: " + err.Error())
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		fatal(fmt.Sprintf("upload -> %d: %s", resp.StatusCode, raw))
	}
	var att struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &att); err != nil {
		fatal("upload decode: " + err.Error())
	}
	if att.ID == "" {
		fatal("upload returned no attachment id")
	}
	return att.ID
}

// attachmentURL presigns one size on demand.
func attachmentURL(ctx context.Context, token, convID, attID, size string) string {
	var resp struct {
		URL string `json:"url"`
	}
	doJSON(ctx, http.MethodGet, "/api/v1/conversations/"+convID+"/attachments/"+attID+"/"+size, "", token, &resp)
	if resp.URL == "" {
		fatal("attachment url empty")
	}
	return resp.URL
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
