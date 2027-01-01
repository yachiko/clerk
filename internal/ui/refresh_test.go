package ui

import (
	"strings"
	"testing"

	"github.com/yachiko/clerk/internal/cache"
)

func TestSuccessfulEmptyRefreshIsNotOffline(t *testing.T) {
	m := newFakeAWSModel(t, "ssm", func(string, []byte) (int, string) { return 200, `{}` })
	m = updateModel(t, m, entriesLoadedMsg{entries: []cache.CacheEntry{{Name: "/stale", Type: "String"}}})

	m = updateModel(t, m, backgroundRefreshCompleteMsg{loadFromCache: true})
	if m.state.OfflineMode {
		t.Error("successful refresh switched to offline mode")
	}
	if len(m.state.Entries) != 0 || len(m.state.FilteredItems) != 0 {
		t.Errorf("stale entries survived: %v", m.state.Entries)
	}
	if !strings.Contains(m.state.StatusMessage, "no parameters") {
		t.Errorf("StatusMessage = %q, want an empty-state message", m.state.StatusMessage)
	}

	m = updateModel(t, m, clearStatusMsg{})
	if view := m.View(); strings.Contains(view, "Offline") || !strings.Contains(view, "No parameters found") {
		t.Error("view does not show a plain empty state")
	}
}
