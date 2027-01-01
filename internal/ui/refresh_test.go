package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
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

// runRefresh runs a background refresh to its end, like the program would, and
// returns the model with every status shown along the way.
func runRefresh(t *testing.T, m Model, ctx context.Context) (Model, []string) {
	t.Helper()
	var statuses []string
	got, cmd := m.Update(m.doBackgroundRefresh(ctx)())
	for cmd != nil {
		msg := cmd()
		got, cmd = got.Update(msg)
		statuses = append(statuses, got.(Model).state.StatusMessage)
		if _, done := msg.(backgroundRefreshCompleteMsg); done {
			break
		}
	}
	return got.(Model), statuses
}

func TestRefreshWithIncompleteTagsShowsInventory(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newFakeAWSModel(t, "ssm", func(target string, _ []byte) (int, string) {
		if target == "AmazonSSM.DescribeParameters" {
			var parameters []string
			for i := range 30 {
				parameters = append(parameters, fmt.Sprintf(`{"Name":"/new/%d","Type":"String","Version":1}`, i))
			}
			return 200, `{"Parameters":[` + strings.Join(parameters, ",") + `]}`
		}
		cancel() // the refresh runs out of time while it fetches tags
		return 200, `{"TagList":[]}`
	})
	m = updateModel(t, m, entriesLoadedMsg{entries: []cache.CacheEntry{{Name: "/stale", Type: "String"}}})
	m.state.OfflineMode = true

	m, _ = runRefresh(t, m, ctx)
	if len(m.state.Entries) != 30 || len(m.state.FilteredItems) != 30 {
		t.Errorf("%d entries are shown, want the 30 refreshed ones", len(m.state.Entries))
	}
	if m.state.OfflineMode || m.state.ErrorMessage != "" {
		t.Errorf("offline = %v, error = %q after the inventory was refreshed", m.state.OfflineMode, m.state.ErrorMessage)
	}
	for _, want := range []string{"30 parameters", "tags are incomplete", "next refresh"} {
		if !strings.Contains(m.state.StatusMessage, want) {
			t.Errorf("status %q does not mention %q", m.state.StatusMessage, want)
		}
	}
}

func TestRefreshProgressNamesItsPhase(t *testing.T) {
	m := newFakeAWSModel(t, "ssm", func(target string, _ []byte) (int, string) {
		if target == "AmazonSSM.DescribeParameters" {
			return 200, `{"Parameters":[{"Name":"/a","Type":"String","Version":1},{"Name":"/b","Type":"String","Version":1}]}`
		}
		return 200, `{"TagList":[]}`
	})
	for _, tt := range []struct {
		name    string
		entries []cache.CacheEntry
		want    []string
	}{
		{"first load", nil, []string{
			"Loading parameters from AWS... (1 parameters found)",
			"Loading parameters from AWS... (2 parameters found)",
			"Loading parameters from AWS... (tags 1 of 2)",
			"Loading parameters from AWS... (tags 2 of 2)",
		}},
		{"refresh", []cache.CacheEntry{{Name: "/a"}}, []string{
			"Refreshing cache... (1 parameters found)",
			"Refreshing cache... (2 parameters found)",
			// The tags are known from the first load, so there is no tag phase.
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := updateModel(t, m, entriesLoadedMsg{entries: tt.entries})
			_, statuses := runRefresh(t, m, context.Background())
			if got := statuses[:len(statuses)-1]; !slices.Equal(got, tt.want) {
				t.Errorf("progress = %q, want %q", got, tt.want)
			}
		})
	}
}
