package serverutil

import (
	"encoding/json"
	"io"
	"os"
	"testing"
)

func TestNewTagsServiceName(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = old })

	logger := newLogger("test-svc")
	logger.Info("hello", "k", "v")

	_ = w.Close()
	out, err := io.ReadAll(r)
	_ = r.Close()
	if err != nil {
		t.Fatalf("read pipe: %v", err)
	}

	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("log output is not one JSON object: %v\n%s", err, out)
	}
	if got["service"] != "test-svc" {
		t.Errorf("service = %v, want %q", got["service"], "test-svc")
	}
	if got["msg"] != "hello" {
		t.Errorf("msg = %v, want %q", got["msg"], "hello")
	}
	if got["k"] != "v" {
		t.Errorf("k = %v, want %q", got["k"], "v")
	}
	if got["level"] != "INFO" {
		t.Errorf("level = %v, want %q", got["level"], "INFO")
	}
}
