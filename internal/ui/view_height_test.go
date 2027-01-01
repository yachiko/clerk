package ui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/yachiko/clerk/internal/cache"
)

// Bubble Tea drops lines from the top of a view that is taller than the
// terminal, so a single extra line hides the title bar.
func TestViewsFillTerminalHeightExactly(t *testing.T) {
	smallest := map[ViewMode]int{ViewModeList: 8, ViewModeTree: 8, ViewModeDescribe: 13}
	for _, entries := range []int{0, 3, 100} {
		m := Model{ready: true, state: State{DescribeHistory: []HistoryEntry{{Version: 1}}, ExpandedPaths: map[string]bool{}}}
		for i := range entries {
			m.state.Entries = append(m.state.Entries, cache.CacheEntry{Name: fmt.Sprintf("/p%d", i), Type: "String"})
		}
		for _, mode := range []ViewMode{ViewModeList, ViewModeTree, ViewModeDescribe} {
			for _, tags := range []map[string]string{nil, {"env": "prod"}} {
				m.state.Mode, m.state.DescribeEntry = mode, &cache.CacheEntry{Name: "/a", Tags: tags}
				for _, height := range []int{1, 5, 7, 8, 9, 12, 13, 14, 15, 20, 24, 50} {
					m.state.Width, m.state.Height = 120, height
					m.filterEntries()
					view := m.View()
					if height < smallest[mode] || mode == ViewModeDescribe && tags != nil && height == smallest[mode] {
						if !strings.HasPrefix(view, "Terminal too small") || lipgloss.Height(view) != 1 {
							t.Errorf("mode %d: view on a terminal with %d lines = %q", mode, height, view)
						}
						continue
					}
					if got := lipgloss.Height(view); got != height {
						t.Errorf("mode %d, %d entries, tags %v: view has %d lines on a terminal with %d", mode, entries, tags, got, height)
					}
				}
			}
		}
	}
}

// crowdedDescribeModel shows a parameter whose value, labels and error all
// need more space than they get.
func crowdedDescribeModel(width, height int) Model {
	labels := []string{"production", "release-2026-12", "rollback-candidate", "verified-by-operations"}
	history := make([]HistoryEntry, 30)
	for i := range history {
		history[i] = HistoryEntry{Version: int64(30 - i), Modified: "2026-12-01T10:00:00Z", Labels: labels}
	}
	tags := map[string]string{}
	for i := range 50 {
		tags[fmt.Sprintf("tag-%02d", i)] = "value"
	}
	return Model{ready: true, state: State{
		Mode: ViewModeDescribe, Width: width, Height: height,
		DescribeEntry:     &cache.CacheEntry{Name: "/a", Type: "String", Tags: tags},
		DescribeParamName: "/a", DescribeHistory: history,
		DescribeValue: strings.Repeat("0123456789", 500) + "END", DescribeValueLoaded: true, ValueLineWrap: true,
	}}
}

func TestCrowdedDescribeViewFitsTerminalHeight(t *testing.T) {
	for _, width := range []int{80, 120} {
		for _, height := range []int{14, 16, 24, 50} {
			for _, message := range []string{"", strings.Repeat("a long error ", 60)} {
				m := crowdedDescribeModel(width, height)
				m = updateModel(t, m, errorMsg(message))
				if got := lipgloss.Height(m.View()); got != height || !strings.Contains(m.View(), "DESCRIBE") {
					t.Errorf("%dx%d, error %v: view has %d lines:\n%s", width, height, message != "", got, m.View())
				}
				m.state.HistoryIndex = 20 // version 10
				if !strings.Contains(m.View(), "▸ v10 ") {
					t.Errorf("%dx%d: the selected version is not visible", width, height)
				}
			}
		}
	}
}

func TestWrappedValueScrollsToItsEnd(t *testing.T) {
	m := crowdedDescribeModel(80, 24)
	if strings.Contains(m.View(), "END") {
		t.Fatal("the value fits without scrolling")
	}
	for range 20 {
		m = updateModel(t, m, tea.KeyMsg{Type: tea.KeyPgDown})
	}
	if !strings.Contains(m.View(), "END") {
		t.Errorf("the end of a long wrapped line is not reachable:\n%s", m.View())
	}
}

func TestDialogsFitTerminalHeight(t *testing.T) {
	confirm := func(action string) func(Model) Model {
		return func(m Model) Model {
			m.state.Confirm = ConfirmState{Active: true, Action: action, Target: "/app/prod/db/password", Input: "typed", ErrorMsg: "wrong"}
			return m
		}
	}
	dialogs := map[string]func(Model) Model{
		"delete": confirm("delete"), "move": confirm("move"), "copy": confirm("copy"),
		"label": func(m Model) Model { return updateModel(t, updateModel(t, m, keyRune('a')), keyRune('x')) },
		"tag": func(m Model) Model {
			m = updateModel(t, m, keyRune('D'))
			m.state.TagSuggestionIndex = 30
			return m
		},
	}
	input := map[string]string{"delete": "typed", "move": "typed", "copy": "typed", "label": "x█", "tag": "▸ "}
	for name, open := range dialogs {
		for _, height := range []int{14, 16, 24, 50} {
			view := open(crowdedDescribeModel(80, height)).View()
			if got := lipgloss.Height(view); got != height || !strings.Contains(view, input[name]) {
				t.Errorf("%s dialog has %d lines on a terminal with %d:\n%s", name, got, height, view)
			}
		}
		if view := open(crowdedDescribeModel(80, 4)).View(); !strings.HasPrefix(view, "Terminal too small") {
			t.Errorf("%s dialog on a terminal with 4 lines = %q", name, view)
		}
	}
}

func TestErrorWithLineBreaksTakesOneLine(t *testing.T) {
	m := Model{ready: true, state: State{Width: 120, Height: 24, ExpandedPaths: map[string]bool{}}}
	m = updateModel(t, m, errorMsg("Failed to copy: exit status 1\nno display\n"))
	if got := lipgloss.Height(m.View()); got != 24 || !strings.Contains(m.View(), "exit status 1 no display") {
		t.Errorf("view has %d lines:\n%s", got, m.View())
	}
}
