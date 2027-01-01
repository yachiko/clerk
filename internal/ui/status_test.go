package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestLabelAndTagStatusWording(t *testing.T) {
	tests := []struct {
		msg  tea.Msg
		want string
	}{
		{labelCompleteMsg{action: "add", label: "prod", version: 3}, "Label 'prod' added to v3"},
		{labelCompleteMsg{action: "remove", label: "prod", version: 3}, "Label 'prod' removed from v3"},
		{labelCompleteMsg{action: "move", label: "prod", version: 3}, "Label 'prod' moved to v3"},
		{tagCompleteMsg{action: "add", key: "env"}, "Tag 'env' added"},
		{tagCompleteMsg{action: "remove", key: "env"}, "Tag 'env' removed"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := updateModel(t, dialogModel(), tt.msg).state.StatusMessage; got != tt.want {
				t.Fatalf("StatusMessage = %q, want %q", got, tt.want)
			}
		})
	}
}
