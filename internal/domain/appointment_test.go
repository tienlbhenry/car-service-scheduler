package domain

import (
	"bytes"
	"testing"

	"github.com/google/uuid"
)

func TestNewIDGeneratesMonotonicUUIDv7(t *testing.T) {
	const count = 20

	var prev ID
	for i := range count {
		id := NewID()
		if id.Version() != 7 {
			t.Fatalf("call %d: Version() = %d, want 7", i, id.Version())
		}
		if id.Variant() != uuid.RFC4122 {
			t.Fatalf("call %d: Variant() = %v, want %v", i, id.Variant(), uuid.RFC4122)
		}
		if i > 0 && bytes.Compare(prev[:], id[:]) >= 0 {
			t.Fatalf("call %d: expected monotonic increase, got prev=%s cur=%s", i, prev, id)
		}
		prev = id
	}
}
