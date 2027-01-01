package ui

import (
	"context"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/yachiko/clerk/internal/aws"
	"github.com/yachiko/clerk/internal/cache"
	"github.com/yachiko/clerk/internal/config"
	"github.com/yachiko/clerk/internal/testutil/fakeaws"
)

// awsHandler answers one JSON-protocol AWS call, identified by its
// X-Amz-Target header, with a status code and a response body.
type awsHandler func(target string, body []byte) (int, string)

// newFakeAWSModel returns a model whose client talks to a local fake endpoint
// and whose cache lives in a temporary home directory.
func newFakeAWSModel(t *testing.T, backend string, handle awsHandler) Model {
	t.Helper()
	fakeaws.Start(t, &fakeaws.Server{
		AccountID: "111111111111", CallerARN: "arn:aws:iam::111111111111:user/x", Region: "eu-west-1",
		Respond: func(r fakeaws.Request) (int, any) {
			status, response := handle(r.Target, r.Body)
			return status, []byte(response)
		},
	})

	client, err := aws.NewClient(context.Background(), aws.ClientOptions{Backend: backend})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cacheMgr, err := cache.NewManager(cfg, "eu-west-1", "111111111111")
	if err != nil {
		t.Fatal(err)
	}
	m := NewModel(client, cacheMgr, cfg)
	m.ready, m.state.Width, m.state.Height = true, 120, 40
	return m
}

// openDescribe opens the describe view for an entry and delivers its load result.
func openDescribe(t *testing.T, m Model, entry cache.CacheEntry) Model {
	t.Helper()
	m = updateModel(t, m, entriesLoadedMsg{entries: []cache.CacheEntry{entry}})
	return runKey(t, m, 'd')
}

// runKey presses a key and, when it yields a command, delivers its message.
func runKey(t *testing.T, m Model, r rune) Model {
	t.Helper()
	got, cmd := m.Update(keyRune(r))
	m = got.(Model)
	if cmd == nil {
		return m
	}
	return updateModel(t, m, cmd())
}

func keyRune(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }
