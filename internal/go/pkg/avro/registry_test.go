package avro_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
)

// fakeRegistry simulates the Confluent-compatible endpoints EnsureSubject
// uses: GET /subjects/{s}/versions/latest and POST /subjects/{s}/versions.
// Subjects are keyed by name; registering an identical schema reuses the
// existing id (real registries dedupe by fingerprint).
type fakeRegistry struct {
	mu     sync.Mutex
	nextID int32
	subs   map[string][]string // subject → registered schema strings (ordered)
	server *httptest.Server
}

func newFakeRegistry() *fakeRegistry {
	f := &fakeRegistry{nextID: 1, subs: map[string][]string{}}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeRegistry) close() { f.server.Close() }

const (
	latestSuffix = "/versions/latest"
	verSuffix    = "/versions"
)

func (f *fakeRegistry) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, latestSuffix):
		subject := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/subjects/"), latestSuffix)
		versions := f.subs[subject]
		if len(versions) == 0 {
			http.NotFound(w, r)
			return
		}
		latest := versions[len(versions)-1]
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": f.idFor(subject, latest), "schema": latest, "version": len(versions),
		})
	case strings.HasSuffix(r.URL.Path, verSuffix):
		subject := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/subjects/"), verSuffix)
		var body struct {
			Schema string `json:"schema"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		// Registry fingerprint dedupe: an identical schema returns its id.
		for _, s := range f.subs[subject] {
			if s == body.Schema {
				_ = json.NewEncoder(w).Encode(map[string]any{"id": f.idFor(subject, s)})
				return
			}
		}
		f.subs[subject] = append(f.subs[subject], body.Schema)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": f.nextID})
		f.nextID++
	default:
		http.NotFound(w, r)
	}
}

// idFor is a deterministic stand-in for the registry's schema-id assignment.
func (f *fakeRegistry) idFor(subject, schema string) int32 {
	for i, s := range f.subs[subject] {
		if s == schema {
			return int32(i + 1)
		}
	}
	return 0
}

func TestEnsureSubjectRegistersWhenMissing(t *testing.T) {
	f := newFakeRegistry()
	defer f.close()
	id, err := sharedavro.EnsureSubject(f.server.URL, "taxonomy.changed-value", `{"type":"record"}`)
	if err != nil {
		t.Fatalf("EnsureSubject: %v", err)
	}
	if id != 1 {
		t.Fatalf("id = %d, want 1", id)
	}
	if len(f.subs["taxonomy.changed-value"]) != 1 {
		t.Fatalf("expected 1 registration, got %d", len(f.subs["taxonomy.changed-value"]))
	}
}

func TestEnsureSubjectReusesIdenticalSchema(t *testing.T) {
	f := newFakeRegistry()
	defer f.close()
	schema := `{"type":"record","fields":[]}`
	if _, err := sharedavro.EnsureSubject(f.server.URL, "t", schema); err != nil {
		t.Fatalf("first EnsureSubject: %v", err)
	}
	id, err := sharedavro.EnsureSubject(f.server.URL, "t", schema)
	if err != nil {
		t.Fatalf("second EnsureSubject: %v", err)
	}
	if id != 1 {
		t.Fatalf("id = %d, want the existing 1 (no re-registration)", id)
	}
	if len(f.subs["t"]) != 1 {
		t.Fatalf("identical schema must not add a version, got %d", len(f.subs["t"]))
	}
}

// Schema evolution: a changed schema registers a NEW version (registry
// compatibility decides acceptance server-side) and returns the new id —
// producers then write messages that consumers decode with the new writer.
func TestEnsureSubjectRegistersChangedSchema(t *testing.T) {
	f := newFakeRegistry()
	defer f.close()
	if _, err := sharedavro.EnsureSubject(f.server.URL, "taxonomy.changed-value", `{"type":"record","name":"A"}`); err != nil {
		t.Fatalf("old EnsureSubject: %v", err)
	}
	id, err := sharedavro.EnsureSubject(f.server.URL, "taxonomy.changed-value", `{"type":"record","name":"A","fields":[{"name":"locations","type":{"type":"array","items":"string"},"default":[]}]}`)
	if err != nil {
		t.Fatalf("new EnsureSubject: %v", err)
	}
	if id != 2 {
		t.Fatalf("id = %d, want 2 (new version)", id)
	}
	if len(f.subs["taxonomy.changed-value"]) != 2 {
		t.Fatalf("expected 2 versions, got %d", len(f.subs["taxonomy.changed-value"]))
	}
}
