package ui

import (
	"strings"
	"testing"

	"github.com/yachiko/clerk/internal/cache"
)

func TestDescribeLoadFailureClearsLoadingState(t *testing.T) {
	m := newFakeAWSModel(t, "ssm", func(string, []byte) (int, string) {
		return 400, `{"__type":"AccessDeniedException","message":"denied"}`
	})
	m = updateModel(t, m, entriesLoadedMsg{entries: []cache.CacheEntry{{Name: "/a", Type: "SecureString"}, {Name: "/b", Type: "SecureString"}}})
	got, load := m.Update(keyRune('d'))
	failure := load()

	got, cmd := got.Update(failure)
	m = got.(Model)
	if m.state.DescribeLoading {
		t.Fatal("view is still loading after a failed load")
	}
	m = updateModel(t, m, cmd())
	view := m.View()
	if strings.Contains(view, "Loading...") || !strings.Contains(view, "denied") {
		t.Fatalf("view does not show the failure; ErrorMessage=%q", m.state.ErrorMessage)
	}
	for _, key := range []rune{'c', 'e'} {
		if _, cmd := m.Update(keyRune(key)); cmd == nil {
			t.Errorf("%q is still blocked after a failed load", key)
		}
	}

	// A late failure of this load must not disturb a newer describe.
	m = updateModel(t, m, keyRune('q'))
	m = updateModel(t, m, clearStatusMsg{})
	m.state.SelectedIndex = 1
	m = updateModel(t, m, keyRune('d'))
	got, cmd = m.Update(failure)
	if cmd != nil || !got.(Model).state.DescribeLoading {
		t.Fatal("stale failure affected a newer describe")
	}
}
