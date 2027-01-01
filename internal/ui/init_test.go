package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestInitLeavesTerminalModesToTheProgram(t *testing.T) {
	m := newFakeAWSModel(t, "ssm", func(string, []byte) (int, string) { return 200, `{}` })
	for _, cmd := range m.Init()().(tea.BatchMsg) {
		switch msg := cmd(); msg {
		case tea.EnableMouseAllMotion(), tea.EnterAltScreen():
			t.Errorf("Init changes a terminal mode: %T", msg)
		}
	}
}
