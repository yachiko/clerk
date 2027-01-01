package ui

import (
	"encoding/json"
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

func TestDialogsAcceptPastedAndMultiByteInput(t *testing.T) {
	confirm := dialogModel()
	confirm.state.Confirm = ConfirmState{Active: true, Action: "move", Target: "/a"}
	dialogs := []struct {
		name  string
		model Model
		input func(Model) string
	}{
		{"confirm", confirm, func(m Model) string { return m.state.Confirm.Input }},
		{"label", updateModel(t, dialogModel(), keyRune('a')), func(m Model) string { return m.state.LabelInput }},
		{"tag", updateModel(t, dialogModel(), keyRune('T')), func(m Model) string { return m.state.TagInput }},
	}
	for _, d := range dialogs {
		t.Run(d.name, func(t *testing.T) {
			steps := []struct {
				key  tea.KeyMsg
				want string
			}{
				{tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/app/new\n"), Paste: true}, "/app/new"},
				{keyRune('ż'), "/app/newż"},
				{tea.KeyMsg{Type: tea.KeyBackspace}, "/app/new"},
				{tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}, "/app/new "},
				{tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("up")}, "/app/new up"},
				{tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}, Alt: true}, "/app/new up"},
			}
			m := d.model
			for _, s := range steps {
				m = updateModel(t, m, s.key)
				if got := d.input(m); got != s.want {
					t.Fatalf("after %q input = %q, want %q", s.key, got, s.want)
				}
			}
		})
	}
}

func TestRemoveTagSubmitsHighlightedTag(t *testing.T) {
	var removed []string
	base := newFakeAWSModel(t, "ssm", func(target string, body []byte) (int, string) {
		var in struct{ TagKeys []string }
		_ = json.Unmarshal(body, &in)
		if target == "AmazonSSM.RemoveTagsFromResource" {
			removed = append(removed, in.TagKeys...)
		}
		return 200, `{}`
	})
	base.state = dialogModel().state
	base.state.DescribeEntry.Tags = map[string]string{"env": "prod"}
	enter := tea.KeyMsg{Type: tea.KeyEnter}

	got, cmd := updateModel(t, base, keyRune('D')).Update(enter)
	if cmd == nil || got.(Model).state.TagInputActive {
		t.Fatalf("enter did not submit the highlighted tag: %q", got.(Model).state.TagError)
	}
	if msg := cmd().(tagCompleteMsg); msg.err != nil || msg.key != "env" || len(removed) != 1 || removed[0] != "env" {
		t.Fatalf("removed %v with result %+v, want env", removed, msg)
	}

	// Typed text, even blank, is never replaced by the highlighted tag.
	blank := updateModel(t, updateModel(t, base, keyRune('D')), tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
	if got, cmd := blank.Update(enter); cmd != nil || got.(Model).state.TagError == "" {
		t.Error("blank input removed a tag")
	}
	// Adding has no highlighted tag to fall back to.
	if got, cmd := updateModel(t, base, keyRune('T')).Update(enter); cmd != nil || got.(Model).state.TagError == "" {
		t.Error("empty input was accepted when adding a tag")
	}
}
