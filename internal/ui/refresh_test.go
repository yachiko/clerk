package ui

import (
	"errors"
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

func TestOfflineModeFollowsRefreshOutcome(t *testing.T) {
	online := false
	m := newFakeAWSModel(t, "ssm", func(target string, body []byte) (int, string) {
		if !online {
			return 400, `{"__type":"ExpiredTokenException","message":"expired"}`
		}
		return secureStringHandler(target, body)
	})
	failure := backgroundRefreshCompleteMsg{err: errors.New("unreachable")}

	if empty := updateModel(t, m, failure); empty.state.OfflineMode {
		t.Error("offline mode set without any cached entries to show")
	}

	entry := cache.CacheEntry{Name: "/a", Type: "SecureString", Version: 2}
	if err := m.cache.Update(entry); err != nil {
		t.Fatal(err)
	}
	m = updateModel(t, m, entriesLoadedMsg{entries: []cache.CacheEntry{entry}})
	m = updateModel(t, m, failure)
	if !strings.Contains(m.View(), "[Offline Mode]") {
		t.Error("list does not show offline mode after a failed refresh")
	}

	// Offline texts appear only when the value really could not be read.
	loading := updateModel(t, m, keyRune('d'))
	if view := loading.View(); strings.Contains(view, "ffline") || !strings.Contains(view, "Loading...") {
		t.Error("describe claims to be offline while it is still loading")
	}
	failed := updateModel(t, runKey(t, m, 'd'), clearStatusMsg{})
	if view := failed.View(); !strings.Contains(view, "SecureString - value not cached") || !strings.Contains(view, "[Offline - ") {
		t.Error("failed describe does not explain that the value is unavailable offline")
	}
	online = true
	loaded := runKey(t, runKey(t, m, 'd'), 'x')
	if view := loaded.View(); strings.Contains(view, "ffline") || !strings.Contains(view, "plaintext-v2") {
		t.Error("describe claims to be offline although the value was loaded")
	}

	m = updateModel(t, m, backgroundRefreshCompleteMsg{loadFromCache: true})
	if m.state.OfflineMode {
		t.Error("successful refresh did not leave offline mode")
	}
}
