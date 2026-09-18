package vision_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fv-fer/emptio/services/trust-service/internal/vision"
)

// The client against a stub model server: the contract is HTTP + JSON, so these
// tests are also the written form of what the machine with the GPU must answer.

func modelServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

func leaves() []vision.Category {
	return []vision.Category{
		{ID: "bicycles", Path: "Sport, hobi i slobodno vrijeme > Bicikli"},
		{ID: "bicycle-parts", Path: "Sport, hobi i slobodno vrijeme > Dijelovi"},
	}
}

func TestSuggestReadsAValidAnswer(t *testing.T) {
	var gotAuth string
	var gotBody map[string]any
	srv := modelServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"category_id": "bicycles", "confidence": 0.82,
			"alternatives": []map[string]any{{"id": "bicycle-parts", "score": 0.11}},
			"model":        "qwen2.5-vl-7b", "latency_ms": 640,
		})
	})
	c := vision.New(srv.URL, "hunter2", 2*time.Second)

	res, err := c.Suggest(context.Background(), []byte("webp-bytes"), "image/webp", leaves())
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	if res.CategoryID != "bicycles" || res.Confidence != 0.82 || res.Model != "qwen2.5-vl-7b" {
		t.Fatalf("result = %+v", res)
	}
	if res.LatencyMS != 640 {
		t.Fatalf("latency = %d, want the model's own number", res.LatencyMS)
	}
	if len(res.Alternatives) != 1 || res.Alternatives[0].ID != "bicycle-parts" {
		t.Fatalf("alternatives = %+v", res.Alternatives)
	}
	if gotAuth != "Bearer hunter2" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	// The image travels as base64 with its content type, and the categories
	// travel WITH the request: the model server holds no copy of the taxonomy.
	img, _ := gotBody["image_base64"].(string)
	if raw, err := base64.StdEncoding.DecodeString(img); err != nil || string(raw) != "webp-bytes" {
		t.Fatalf("image = %q (err %v)", img, err)
	}
	if gotBody["content_type"] != "image/webp" {
		t.Fatalf("content_type = %v", gotBody["content_type"])
	}
	cats, _ := gotBody["categories"].([]any)
	if len(cats) != 2 {
		t.Fatalf("categories = %v, want the two leaves sent", gotBody["categories"])
	}
}

// TestSuggestDiscardsACategoryThatWasNotSent: a model that invents an id must
// not have somebody's photo filed under a category that does not exist.
func TestSuggestDiscardsACategoryThatWasNotSent(t *testing.T) {
	srv := modelServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"category_id": "spaceships", "confidence": 0.99, "model": "stub",
		})
	})
	c := vision.New(srv.URL, "", 2*time.Second)

	if _, err := c.Suggest(context.Background(), []byte("img"), "image/webp", leaves()); err == nil {
		t.Fatal("an invented category was accepted")
	}
}

// TestSuggestDropsAlternativesOutsideTheList: the same rule for the runners-up,
// and the chosen category is never repeated as its own alternative.
func TestSuggestDropsAlternativesOutsideTheList(t *testing.T) {
	srv := modelServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"category_id": "bicycles", "confidence": 0.7, "model": "stub",
			"alternatives": []map[string]any{
				{"id": "bicycles", "score": 0.7},
				{"id": "spaceships", "score": 0.5},
				{"id": "bicycle-parts", "score": 0.2},
			},
		})
	})
	c := vision.New(srv.URL, "", 2*time.Second)

	res, err := c.Suggest(context.Background(), []byte("img"), "image/webp", leaves())
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	if len(res.Alternatives) != 1 || res.Alternatives[0].ID != "bicycle-parts" {
		t.Fatalf("alternatives = %+v", res.Alternatives)
	}
}

// TestSuggestReportsABusyModelAsAnError: 503 is the model's "one at a time"
// answer, and it must reach the caller as "no suggestion", not as a crash.
func TestSuggestReportsAFailureAsAnError(t *testing.T) {
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusInternalServerError, http.StatusUnauthorized, http.StatusRequestEntityTooLarge} {
		srv := modelServer(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte("nope"))
		})
		c := vision.New(srv.URL, "", 2*time.Second)
		if _, err := c.Suggest(context.Background(), []byte("img"), "image/webp", leaves()); err == nil {
			t.Fatalf("status %d was reported as a suggestion", status)
		}
	}
}

// TestSuggestHonoursTheTimeout: a model that is thinking too long must not hold
// the seller's request open.
func TestSuggestHonoursTheTimeout(t *testing.T) {
	srv := modelServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"category_id": "bicycles", "confidence": 0.9})
	})
	c := vision.New(srv.URL, "", 150*time.Millisecond)

	started := time.Now()
	_, err := c.Suggest(context.Background(), []byte("img"), "image/webp", leaves())
	if err == nil {
		t.Fatal("a timeout was reported as an answer")
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("the call took %s, want it bounded by the 150ms timeout", elapsed)
	}
}

// TestSuggestWithoutAnImageOrCategories: both are "nothing to ask about", and
// both are errors the caller turns into the heuristic answer.
func TestSuggestWithoutAnImageOrCategories(t *testing.T) {
	srv := modelServer(t, func(http.ResponseWriter, *http.Request) { t.Error("the server was called") })
	c := vision.New(srv.URL, "", time.Second)

	if _, err := c.Suggest(context.Background(), nil, "image/webp", leaves()); err == nil {
		t.Fatal("no image was accepted")
	}
	if _, err := c.Suggest(context.Background(), []byte("img"), "image/webp", nil); err == nil {
		t.Fatal("no categories was accepted")
	}
}

// TestNewReturnsNilWithoutAURL: "the feature is off" is a nil client, not an
// error at boot — a deployment without a GPU must start.
func TestNewReturnsNilWithoutAURL(t *testing.T) {
	if c := vision.New("", "token", time.Second); c != nil {
		t.Fatalf("New(\"\") = %+v, want nil", c)
	}
	var c *vision.Client
	if _, err := c.Suggest(context.Background(), []byte("img"), "image/webp", leaves()); err == nil {
		t.Fatal("a nil client must error rather than panic")
	}
}

// TestHealth: the probe that makes "the model PC is off" visible.
func TestHealth(t *testing.T) {
	up := true
	srv := modelServer(t, func(w http.ResponseWriter, _ *http.Request) {
		if !up {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok","backend":"stub","loaded":true}`))
	})
	c := vision.New(srv.URL, "tok", time.Second)
	if err := c.Health(context.Background()); err != nil {
		t.Fatalf("health: %v", err)
	}
	up = false
	if err := c.Health(context.Background()); err == nil {
		t.Fatal("a failing healthz was reported as healthy")
	}
}

// TestSuggestClampsAConfidenceOutOfRange: a model that answers 7.0 must not be
// able to clear any threshold by arithmetic accident.
func TestSuggestClampsAConfidenceOutOfRange(t *testing.T) {
	srv := modelServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"category_id": "bicycles", "confidence": 7.0})
	})
	c := vision.New(srv.URL, "", time.Second)
	res, err := c.Suggest(context.Background(), []byte("img"), "image/webp", leaves())
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	if res.Confidence != 1 {
		t.Fatalf("confidence = %v, want it clamped to 1", res.Confidence)
	}
}

// TestSuggestAcceptsAnEmptyAnswer: "I have no idea" is a legitimate answer and
// not an error — the caller then uses the heuristic.
func TestSuggestAcceptsAnEmptyAnswer(t *testing.T) {
	srv := modelServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.TrimSpace(`{"category_id":"","confidence":0}`)))
	})
	c := vision.New(srv.URL, "", time.Second)
	res, err := c.Suggest(context.Background(), []byte("img"), "image/webp", leaves())
	if err != nil {
		t.Fatalf("an empty answer must not be an error: %v", err)
	}
	if res.CategoryID != "" {
		t.Fatalf("result = %+v", res)
	}
}
