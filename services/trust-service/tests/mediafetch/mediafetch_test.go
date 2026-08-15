package mediafetch_test

import (
	"context"
	"errors"
	"testing"

	"github.com/fv-fer/emptio/services/trust-service/internal/mediafetch"
)

// fakeStorage returns bytes only for keys in the map; everything else 404s.
type fakeStorage struct {
	objects map[string][]byte
	gotKeys []string
}

func (f *fakeStorage) Get(_ context.Context, _, key string) ([]byte, error) {
	f.gotKeys = append(f.gotKeys, key)
	if data, ok := f.objects[key]; ok {
		return data, nil
	}
	return nil, errors.New("no such key")
}

func TestFetchPrefersWebVariant(t *testing.T) {
	fs := &fakeStorage{objects: map[string][]byte{
		"proc/med-1/web.webp":   []byte("web"),
		"proc/med-1/thumb.webp": []byte("thumb"),
		"orig/med-1":            []byte("orig"),
	}}
	f := mediafetch.New(fs)

	data, ct, err := f.Fetch(context.Background(), "med-1")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if string(data) != "web" || ct != "image/webp" {
		t.Fatalf("data = %q ct = %q, want web / image/webp", data, ct)
	}
	if len(fs.gotKeys) != 1 || fs.gotKeys[0] != "proc/med-1/web.webp" {
		t.Fatalf("tried keys = %v, want only web.webp", fs.gotKeys)
	}
}

func TestFetchFallsBackToThumb(t *testing.T) {
	fs := &fakeStorage{objects: map[string][]byte{
		"proc/med-1/thumb.webp": []byte("poster"),
	}}
	f := mediafetch.New(fs)

	data, ct, err := f.Fetch(context.Background(), "med-1")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if string(data) != "poster" || ct != "image/webp" {
		t.Fatalf("data = %q ct = %q, want poster / image/webp", data, ct)
	}
	want := []string{"proc/med-1/web.webp", "proc/med-1/thumb.webp"}
	if len(fs.gotKeys) != 2 || fs.gotKeys[0] != want[0] || fs.gotKeys[1] != want[1] {
		t.Fatalf("tried keys = %v, want %v", fs.gotKeys, want)
	}
}

func TestFetchFallsBackToOriginal(t *testing.T) {
	fs := &fakeStorage{objects: map[string][]byte{
		"orig/med-1": []byte("fullres"),
	}}
	f := mediafetch.New(fs)

	data, ct, err := f.Fetch(context.Background(), "med-1")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if string(data) != "fullres" || ct != "application/octet-stream" {
		t.Fatalf("data = %q ct = %q, want fullres / octet-stream", data, ct)
	}
}

func TestFetchAllVariantsMissing(t *testing.T) {
	f := mediafetch.New(&fakeStorage{})
	if _, _, err := f.Fetch(context.Background(), "med-404"); err == nil {
		t.Fatal("want error when no variant exists")
	}
}
