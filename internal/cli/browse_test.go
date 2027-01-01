package cli

import (
	"bytes"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// initModel runs one command on start and is otherwise inert.
type initModel struct{ init tea.Cmd }

func (m initModel) Init() tea.Cmd                       { return m.init }
func (m initModel) Update(tea.Msg) (tea.Model, tea.Cmd) { return m, nil }
func (m initModel) View() string                        { return "" }

func TestBrowseProgramTerminalModes(t *testing.T) {
	var out bytes.Buffer
	p := newBrowseProgram(initModel{init: tea.Quit}, tea.WithInput(nil), tea.WithOutput(&out))
	if _, err := p.Run(); err != nil {
		t.Fatal(err)
	}
	for sequence, want := range map[string]bool{
		"\x1b[?1049h": true,  // alternate screen
		"\x1b[?1002h": true,  // mouse cell motion
		"\x1b[?1003h": false, // all mouse motion
	} {
		if got := strings.Contains(out.String(), sequence); got != want {
			t.Errorf("output contains %q = %v, want %v", sequence, got, want)
		}
	}
}
