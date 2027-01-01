package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/yachiko/clerk/internal/cache"
	"github.com/yachiko/clerk/internal/config"
)

func TestCancelKeysLeaveSearchField(t *testing.T) {
	for _, key := range []tea.KeyType{tea.KeyEsc, tea.KeyCtrlC} {
		t.Run(tea.KeyMsg{Type: key}.String(), func(t *testing.T) {
			m := NewModel(nil, nil, &config.Config{})
			m.state.Entries = []cache.CacheEntry{{Name: "/app/db"}, {Name: "/web"}}
			m = updateModel(t, updateModel(t, m, keyRune('/')), keyRune('/'))
			m = updateModel(t, m, keyRune('a'))
			if !m.state.SearchActive || m.state.CurrentSuggestion == "" {
				t.Fatalf("search active = %v, suggestion = %q", m.state.SearchActive, m.state.CurrentSuggestion)
			}

			got, cmd := m.Update(tea.KeyMsg{Type: key})
			m = got.(Model)
			if m.state.SearchActive || m.searchInput.Focused() || m.state.CurrentSuggestion != "" {
				t.Errorf("search field is still active, suggestion = %q", m.state.CurrentSuggestion)
			}
			if m.state.SearchQuery != "/a" || len(m.state.FilteredItems) != 1 {
				t.Errorf("filter = %q with %d entries, want it kept", m.state.SearchQuery, len(m.state.FilteredItems))
			}
			if m.quitting || cmd != nil {
				t.Error("the key quit the browser")
			}
		})
	}
}
