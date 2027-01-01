package ui

import (
	"encoding/json"
	"testing"

	"github.com/yachiko/clerk/internal/aws"
)

func TestTrimEditorNewline(t *testing.T) {
	tests := []struct {
		name, original, edited, want string
	}{
		{"unchanged value with added LF", "hunter2", "hunter2\n", "hunter2"},
		{"unchanged value with added CRLF", "hunter2", "hunter2\r\n", "hunter2"},
		{"no newline added", "hunter2", "hunter3", "hunter3"},
		{"only one terminator is removed", "a", "a\n\n", "a\n"},
		{"inner newlines are kept", "a\nb", "a\nc\n", "a\nc"},
		{"original LF is kept", "a\n", "b\n", "b\n"},
		{"original CRLF is kept", "a\r\n", "b\r\n", "b\r\n"},
		{"deliberately removed newline stays removed", "a\n", "a", "a"},
		{"lone CR is not a terminator", "a", "a\r", "a\r"},
		{"emptied file", "a", "\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := trimEditorNewline(tt.original, tt.edited); got != tt.want {
				t.Fatalf("trimEditorNewline(%q, %q) = %q, want %q", tt.original, tt.edited, got, tt.want)
			}
		})
	}
}

func TestSaveEditDropsEditorNewline(t *testing.T) {
	var written []string
	m := newFakeAWSModel(t, "ssm", func(target string, body []byte) (int, string) {
		switch target {
		case "AmazonSSM.GetParameter":
			return 200, `{"Parameter":{"Name":"/a","Type":"String","Value":"hunter2","Version":1}}`
		case "AmazonSSM.PutParameter":
			var in struct{ Value string }
			_ = json.Unmarshal(body, &in)
			written = append(written, in.Value)
			return 200, `{"Version":2}`
		}
		return 400, `{"__type":"ValidationException","message":"unexpected call"}`
	})
	original := aws.Parameter{Name: "/a", Type: "String", Value: "hunter2", Version: 1}

	if msg := m.saveEdit("/a", original, "hunter2\n"); msg != statusMsg("No changes made") || len(written) != 0 {
		t.Fatalf("saving without a change produced %#v and wrote %q", msg, written)
	}
	m.saveEdit("/a", original, "hunter3\n")
	if len(written) != 1 || written[0] != "hunter3" {
		t.Fatalf("wrote %q, want [\"hunter3\"]", written)
	}
}
