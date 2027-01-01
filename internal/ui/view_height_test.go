package ui

import (
	"fmt"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/yachiko/clerk/internal/cache"
)

// Bubble Tea drops lines from the top of a view that is taller than the
// terminal, so a single extra line hides the title bar.
func TestViewsFillTerminalHeightExactly(t *testing.T) {
	for _, entries := range []int{0, 3, 100} {
		m := Model{ready: true, state: State{DescribeHistory: []HistoryEntry{{Version: 1}}, ExpandedPaths: map[string]bool{}}}
		for i := range entries {
			m.state.Entries = append(m.state.Entries, cache.CacheEntry{Name: fmt.Sprintf("/p%d", i), Type: "String"})
		}
		for _, mode := range []ViewMode{ViewModeList, ViewModeTree, ViewModeDescribe} {
			for _, tags := range []map[string]string{nil, {"env": "prod"}} {
				m.state.Mode, m.state.DescribeEntry = mode, &cache.CacheEntry{Name: "/a", Tags: tags}
				for _, height := range []int{20, 24, 50} {
					m.state.Width, m.state.Height = 120, height
					m.filterEntries()
					if got := lipgloss.Height(m.View()); got != height {
						t.Errorf("mode %d, %d entries, tags %v: view has %d lines on a terminal with %d", mode, entries, tags, got, height)
					}
				}
			}
		}
	}
}
