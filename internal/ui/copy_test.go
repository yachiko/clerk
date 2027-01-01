package ui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/yachiko/clerk/internal/aws"
)

func TestPartialCopyListsDestinationAndReportsError(t *testing.T) {
	tests := []struct {
		name string
		// readBack answers the read that verifies the written destination.
		readBack func() (int, string)
		reason   string
	}{
		{"verification mismatch", func() (int, string) {
			return 200, `{"Parameter":{"Name":"/b","Type":"String","Value":"other","Version":1}}`
		}, "verification failed"},
		{"destination not readable", func() (int, string) {
			return 400, `{"__type":"AccessDeniedException","message":"read denied"}`
		}, "read denied"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			written := false
			m := newFakeAWSModel(t, "ssm", func(target string, body []byte) (int, string) {
				var in struct{ Name string }
				_ = json.Unmarshal(body, &in)
				switch target {
				case "AmazonSSM.GetParameter":
					if in.Name == "/b" {
						if written {
							return tt.readBack()
						}
						return 400, `{"__type":"ParameterNotFound","message":"missing"}`
					}
					return 200, fmt.Sprintf(`{"Parameter":{"Name":%q,"Type":"String","Value":"v","Version":4}}`, in.Name)
				case "AmazonSSM.DescribeParameters":
					return 200, `{"Parameters":[{"Name":"/a","Type":"String"}]}`
				case "AmazonSSM.ListTagsForResource":
					return 200, `{"TagList":[]}`
				case "AmazonSSM.PutParameter":
					written = true
					return 200, `{"Version":1}`
				}
				return 400, `{"__type":"ValidationException","message":"unexpected call"}`
			})

			got, cmd := m.Update(m.copySecretAs("/a", "/b")())
			m = got.(Model)
			batch, ok := cmd().(tea.BatchMsg)
			if !ok {
				t.Fatal("partial copy did not reload the entries")
			}
			for _, c := range batch {
				m = updateModel(t, m, c())
			}

			if len(m.state.Entries) != 1 || m.state.Entries[0].Name != "/b" || m.state.Entries[0].Type != "String" || m.state.Entries[0].Version != 1 {
				t.Errorf("entries = %+v, want version 1 of /b", m.state.Entries)
			}
			for _, want := range []string{"Copy incomplete: /b was created", tt.reason} {
				if !strings.Contains(m.state.ErrorMessage, want) {
					t.Errorf("error %q does not mention %q", m.state.ErrorMessage, want)
				}
			}
		})
	}
}

func TestFailedCopyListsNothing(t *testing.T) {
	m := newFakeAWSModel(t, "ssm", func(string, []byte) (int, string) {
		return 400, `{"__type":"AccessDeniedException","message":"denied"}`
	})
	_, cmd := m.Update(m.copySecretAs("/a", "/b")())
	if msg, ok := cmd().(errorMsg); !ok || !strings.HasPrefix(string(msg), "Copy failed: ") {
		t.Errorf("message = %#v", msg)
	}
	if _, ok := m.cache.Get("/b"); ok {
		t.Error("a destination that was never written is cached")
	}
}

func TestTransferredEntryTagsCompleteOnlyWhenKnown(t *testing.T) {
	for _, tags := range []map[string]string{nil, {}, {"env": "prod"}} {
		destination := &aws.Parameter{Name: "/b", Type: "String", Version: 1, Tags: tags}
		for _, msg := range []tea.Msg{
			moveCompleteMsg{source: "/a", target: "/b", destination: destination},
			copyCompleteMsg{source: "/a", target: "/b", destination: destination},
		} {
			m := newFakeAWSModel(t, "ssm", func(string, []byte) (int, string) { return 200, `{}` })
			updateModel(t, m, msg)
			entry, ok := m.cache.Get("/b")
			if !ok {
				t.Fatalf("%T: destination is not cached", msg)
			}
			if known := tags != nil; entry.TagsComplete != known || entry.TagsFetchedAt.IsZero() == known {
				t.Errorf("%T with tags %v: complete=%v fetchedAt=%v", msg, tags, entry.TagsComplete, entry.TagsFetchedAt)
			}
		}
	}
}
