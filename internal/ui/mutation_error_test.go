package ui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/yachiko/clerk/internal/aws"
)

// denyOnly fails the given operation with an IAM denial. All others succeed,
// with "/b" missing until it has been written.
func denyOnly(operation string) awsHandler {
	written := false
	return func(target string, body []byte) (int, string) {
		var in struct{ Name string }
		_ = json.Unmarshal(body, &in)
		name := strings.TrimPrefix(target, "AmazonSSM.")
		if name == operation {
			return 400, fmt.Sprintf(`{"__type":"AccessDeniedException","message":"User: arn:aws:sts::111111111111:assumed-role/reader/me is not authorized to perform: ssm:%s on resource: arn:aws:ssm:eu-west-1:111111111111:parameter/a"}`, operation)
		}
		switch name {
		case "GetParameter":
			if in.Name == "/b" && !written {
				return 400, `{"__type":"ParameterNotFound","message":"missing"}`
			}
			return 200, fmt.Sprintf(`{"Parameter":{"Name":%q,"Type":"String","Value":"v","Version":1}}`, in.Name)
		case "DescribeParameters":
			return 200, `{"Parameters":[{"Name":"/a","Type":"String"}]}`
		case "PutParameter":
			written = true
			return 200, `{"Version":1}`
		}
		return 200, `{}`
	}
}

// deliver runs a command and everything it leads to, except for timers.
func deliver(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			m = deliver(t, m, c)
		}
		return m
	}
	got, next := m.Update(msg)
	m = got.(Model)
	if _, shown := msg.(errorMsg); next == nil || shown {
		return m
	}
	return deliver(t, m, next)
}

func TestFailedChangesShowErrorDetail(t *testing.T) {
	original := aws.Parameter{Name: "/a", Type: "String", Value: "old", Version: 1}
	tests := []struct {
		name, denied string
		run          func(m Model) tea.Cmd
		want         string // text before the error detail
	}{
		{"delete", "DeleteParameter", func(m Model) tea.Cmd { return m.deleteSecret("/a") }, "Delete failed: "},
		{"move", "PutParameter", func(m Model) tea.Cmd { return m.moveSecret("/a", "/b") }, "Move failed: write destination: failed to put parameter: "},
		{"partial move", "DeleteParameter", func(m Model) tea.Cmd { return m.moveSecret("/a", "/b") },
			"Move incomplete: /b was created, but /a was retained: destination verified but source deletion outcome is unknown; verify both parameters before retrying: failed to delete parameter: "},
		{"copy", "PutParameter", func(m Model) tea.Cmd { return m.copySecretAs("/a", "/b") }, "Copy failed: write destination: failed to put parameter: "},
		{"edit without read access", "GetParameter", func(m Model) tea.Cmd { return m.editSecret("/a") }, "failed to get parameter: "},
		{"edit without write access", "PutParameter", func(m Model) tea.Cmd {
			return func() tea.Msg { return m.saveEdit("/a", original, "new") }
		}, "failed to update: failed to put parameter: "},
		{"add label", "LabelParameterVersion", func(m Model) tea.Cmd { return m.executeLabelAction("add", "prod", 1) }, "Label add failed: "},
		{"remove tag", "RemoveTagsFromResource", func(m Model) tea.Cmd { return m.executeTagAction("remove", "env") }, "Tag remove failed: "},
		{"reload tags after a change", "ListTagsForResource", func(m Model) tea.Cmd { return m.refreshTags() }, "Failed to refresh tags: "},
		{"reload history after a change", "GetParameterHistory", func(m Model) tea.Cmd { return m.refreshHistory() }, "Failed to refresh history: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newFakeAWSModel(t, "ssm", denyOnly(tt.denied))
			m.state = dialogModel().state
			m.state.ExpandedPaths = map[string]bool{}
			m = deliver(t, m, tt.run(m))
			want := tt.want + "AccessDeniedException: not authorized: ssm:" + tt.denied + " on arn:aws:ssm:eu-west-1:111111111111:parameter/a (User: arn:aws:sts::111111111111:assumed-role/reader/me)"
			if m.state.ErrorMessage != want {
				t.Errorf("error = %q\nwant    %q", m.state.ErrorMessage, want)
			}
		})
	}
}
