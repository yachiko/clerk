package ui

import (
	"testing"

	"github.com/yachiko/clerk/internal/config"
)

func TestCloseShutsDownClipboard(t *testing.T) {
	m := NewModel(nil, nil, config.DefaultConfig())
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	// A closed manager rejects the copy before reaching the system clipboard,
	// so a fetch that finishes after the UI ended cannot leave a secret there.
	if msg, ok := m.copyValue("secret")().(errorMsg); !ok {
		t.Fatalf("copy after Close returned %#v", msg)
	}
}
