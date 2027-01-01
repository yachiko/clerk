package ui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/yachiko/clerk/internal/cache"
)

func TestPartialMoveKeepsSourceAndReportsError(t *testing.T) {
	destinationWritten := false
	m := newFakeAWSModel(t, "ssm", func(target string, body []byte) (int, string) {
		var in struct{ Name string }
		_ = json.Unmarshal(body, &in)
		switch target {
		case "AmazonSSM.GetParameter":
			if in.Name == "/b" && !destinationWritten {
				return 400, `{"__type":"ParameterNotFound","message":"missing"}`
			}
			return 200, fmt.Sprintf(`{"Parameter":{"Name":%q,"Type":"String","Value":"v","Version":1}}`, in.Name)
		case "AmazonSSM.DescribeParameters":
			return 200, `{"Parameters":[{"Name":"/a","Type":"String"}]}`
		case "AmazonSSM.ListTagsForResource":
			return 200, `{"TagList":[]}`
		case "AmazonSSM.PutParameter":
			destinationWritten = true
			return 200, `{"Version":1}`
		}
		return 400, `{"__type":"AccessDeniedException","message":"delete denied"}`
	})
	source := cache.CacheEntry{Name: "/a", Type: "String", Version: 1}
	if err := m.cache.Update(source); err != nil {
		t.Fatal(err)
	}

	got, cmd := m.Update(m.moveSecret("/a", "/b")())
	m = got.(Model)
	batch, ok := cmd().(tea.BatchMsg)
	if !ok {
		t.Fatalf("partial move did not reload the entries")
	}
	for _, c := range batch {
		m = updateModel(t, m, c())
	}

	for _, name := range []string{"/a", "/b"} {
		if _, ok := m.cache.Get(name); !ok {
			t.Errorf("%s is missing from the cache", name)
		}
	}
	if len(m.state.Entries) != 2 {
		t.Errorf("list shows %d entries, want both source and destination", len(m.state.Entries))
	}
	if m.state.StatusMessage != "" {
		t.Errorf("partial move reported as success: %q", m.state.StatusMessage)
	}
	for _, want := range []string{"/b was created", "/a was retained", "delete denied"} {
		if !strings.Contains(m.state.ErrorMessage, want) {
			t.Errorf("error %q does not mention %q", m.state.ErrorMessage, want)
		}
	}
}
