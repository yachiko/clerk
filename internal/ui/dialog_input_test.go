package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/yachiko/clerk/internal/cache"
)

// dialogModel returns a describe view on which a dialog can be opened with
// "a" (add label) or "T" (add tag).
func dialogModel() Model {
	return Model{state: State{
		Mode:              ViewModeDescribe,
		PreviousMode:      ViewModeList,
		DescribeParamName: "/a",
		DescribeEntry:     &cache.CacheEntry{Name: "/a"},
		DescribeHistory:   []HistoryEntry{{Version: 1}},
	}}
}

func TestDescribeDialogsAcceptLetterQ(t *testing.T) {
	label := updateModel(t, updateModel(t, dialogModel(), keyRune('a')), keyRune('q'))
	if label.state.Mode != ViewModeDescribe || !label.state.LabelInputActive || label.state.LabelInput != "q" {
		t.Fatalf("label dialog: mode=%d active=%v input=%q", label.state.Mode, label.state.LabelInputActive, label.state.LabelInput)
	}
	tag := updateModel(t, updateModel(t, dialogModel(), keyRune('T')), keyRune('q'))
	if tag.state.Mode != ViewModeDescribe || !tag.state.TagInputActive || tag.state.TagInput != "q" {
		t.Fatalf("tag dialog: mode=%d active=%v input=%q", tag.state.Mode, tag.state.TagInputActive, tag.state.TagInput)
	}
}

func TestLeavingDescribeResetsDialogs(t *testing.T) {
	for _, open := range []rune{'a', 'T'} {
		m := updateModel(t, updateModel(t, dialogModel(), keyRune(open)), keyRune('x'))
		m = updateModel(t, m, tea.KeyMsg{Type: tea.KeyCtrlC})
		if m.state.Mode != ViewModeList {
			t.Fatalf("ctrl+c in the %q dialog did not leave the describe view", open)
		}
		if m.state.LabelInputActive || m.state.TagInputActive || m.state.LabelInput != "" || m.state.TagInput != "" {
			t.Fatalf("the %q dialog survived leaving the describe view", open)
		}
	}
}

func TestQStillClosesDescribeWithoutDialog(t *testing.T) {
	if m := updateModel(t, dialogModel(), keyRune('q')); m.state.Mode != ViewModeList {
		t.Fatal("q no longer closes the describe view")
	}
}
