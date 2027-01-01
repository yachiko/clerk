package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestInlineDescribeErrorsAreScheduledToClear(t *testing.T) {
	for key, want := range map[rune]string{
		'r': "No labels on this version",
		'm': "No labels to move",
		'D': "No tags on this parameter",
	} {
		got, cmd := dialogModel().Update(keyRune(key))
		if cmd == nil {
			t.Errorf("%q: error is shown without being scheduled to clear", key)
			continue
		}
		got, clear := got.Update(cmd())
		if got.(Model).state.ErrorMessage != want || clear == nil {
			t.Errorf("%q: error = %q, scheduled to clear = %v", key, got.(Model).state.ErrorMessage, clear != nil)
		}
	}
}

func TestCtrlCCancelsConfirmDialog(t *testing.T) {
	for _, action := range []string{"delete", "move", "copy"} {
		m := Model{state: State{Mode: ViewModeList, Confirm: ConfirmState{Active: true, Action: action, Target: "/a", Input: "typed"}}}
		got, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
		m = got.(Model)
		if m.state.Confirm != (ConfirmState{}) {
			t.Errorf("%s dialog is still open", action)
		}
		if cmd != nil || m.quitting {
			t.Errorf("ctrl+c in the %s dialog did more than cancel it", action)
		}
	}
}
