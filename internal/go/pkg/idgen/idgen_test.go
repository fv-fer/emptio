package idgen_test

import (
	"encoding/hex"
	"testing"

	sharedidgen "github.com/fv-fer/emptio/internal/pkg/idgen"
)

func TestNewIDFormat(t *testing.T) {
	id := sharedidgen.NewID()
	if len(id) != 32 {
		t.Fatalf("id length = %d, want 32 (got %q)", len(id), id)
	}
	if _, err := hex.DecodeString(id); err != nil {
		t.Fatalf("id %q is not hex: %v", id, err)
	}
}

func TestNewIDUniqueness(t *testing.T) {
	seen := make(map[string]bool, 1000)
	for i := 0; i < 1000; i++ {
		id := sharedidgen.NewID()
		if seen[id] {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = true
	}
}
