package ui

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/yachiko/clerk/internal/aws"
	"github.com/yachiko/clerk/internal/cache"
	"github.com/yachiko/clerk/internal/config"
)

// awsHandler answers one JSON-protocol AWS call, identified by its
// X-Amz-Target header, with a status code and a response body.
type awsHandler func(target string, body []byte) (int, string)

// newFakeAWSModel returns a model whose client talks to a local fake endpoint
// and whose cache lives in a temporary home directory.
func newFakeAWSModel(t *testing.T, backend string, handle awsHandler) Model {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		target := r.Header.Get("X-Amz-Target")
		if target == "" {
			w.Header().Set("Content-Type", "text/xml")
			_, _ = fmt.Fprint(w, `<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult><Arn>arn:aws:iam::111111111111:user/x</Arn><UserId>X</UserId><Account>111111111111</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`)
			return
		}
		status, response := handle(target, body)
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		w.WriteHeader(status)
		_, _ = fmt.Fprint(w, response)
	}))
	t.Cleanup(srv.Close)

	home := t.TempDir()
	for name, value := range map[string]string{
		"HOME":                        home,
		"AWS_CONFIG_FILE":             filepath.Join(home, "config"),
		"AWS_SHARED_CREDENTIALS_FILE": filepath.Join(home, "credentials"),
		"AWS_PROFILE":                 "",
		"AWS_ENDPOINT_URL":            srv.URL,
		"AWS_ACCESS_KEY_ID":           "AKIAFAKE",
		"AWS_SECRET_ACCESS_KEY":       "fake",
		"AWS_SESSION_TOKEN":           "",
		"AWS_REGION":                  "eu-west-1",
		"AWS_EC2_METADATA_DISABLED":   "true",
	} {
		t.Setenv(name, value)
	}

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
