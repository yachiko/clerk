package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/yachiko/clerk/internal/cache"
)

// deepTreeModel shows one parameter below two open directories, so the tree
// has more rows than the list has entries.
func deepTreeModel(t *testing.T) Model {
	t.Helper()
	m := Model{state: State{
		Mode: ViewModeTree, PreviousMode: ViewModeTree, SortAscending: true, Height: 24,
		Entries:       []cache.CacheEntry{{Name: "/a/b/leaf", Type: "String"}},
		ExpandedPaths: map[string]bool{"/a": true, "/a/b": true},
	}}
	m.filterEntries()
	m = updateModel(t, m, tea.KeyMsg{Type: tea.KeyEnd})
	if len(m.state.TreeNodes) != 3 || m.state.SelectedIndex != 2 {
		t.Fatalf("selected row %d of %d, want the last of 3", m.state.SelectedIndex, len(m.state.TreeNodes))
	}
	return m
}

func TestTreeSelectionSurvivesFiltering(t *testing.T) {
	m := deepTreeModel(t)
	m.state.SearchQuery = "leaf"
	m.filterEntries()
	if m.state.SelectedIndex != 2 {
		t.Errorf("selection jumped to row %d", m.state.SelectedIndex)
	}
	if entry := m.getSelectedEntry(); entry == nil || entry.Name != "/a/b/leaf" {
		t.Errorf("selected entry = %v", entry)
	}

	m.state.SearchQuery = "no such parameter"
	m.filterEntries()
	if m.state.SelectedIndex != 0 {
		t.Errorf("selection %d points past the end of an empty tree", m.state.SelectedIndex)
	}
}

func TestTreeSelectionSurvivesUpdateWhileDescribing(t *testing.T) {
	m := deepTreeModel(t)
	m.state.Mode = ViewModeDescribe
	m.filterEntries() // as after a refresh, an edit or a tag change
	m.closeDescribe()
	if m.state.Mode != ViewModeTree || m.state.SelectedIndex != 2 {
		t.Errorf("after describe: mode %d, row %d, want the tree with row 2", m.state.Mode, m.state.SelectedIndex)
	}
}
