package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/yachiko/clerk/internal/cache"
)

const fakeCiphertext = "AQICAHh-KMS-CIPHERTEXT-BLOB"

// secureStringHandler serves a SecureString with versions 1 and 2.
func secureStringHandler(target string, body []byte) (int, string) {
	switch target {
	case "AmazonSSM.GetParameter":
		var in struct {
			Name           string
			WithDecryption bool
		}
		_ = json.Unmarshal(body, &in)
		version, value := 2, fakeCiphertext
		if strings.HasSuffix(in.Name, ":1") {
			version = 1
		}
		if in.WithDecryption {
			value = fmt.Sprintf("plaintext-v%d", version)
		}
		return 200, fmt.Sprintf(`{"Parameter":{"Name":"/a","Type":"SecureString","Value":%q,"Version":%d,"LastModifiedDate":1.7e9}}`, value, version)
	case "AmazonSSM.GetParameterHistory":
		return 200, fmt.Sprintf(`{"Parameters":[{"Name":"/a","Type":"SecureString","Value":%[1]q,"Version":1,"LastModifiedDate":1.6e9},{"Name":"/a","Type":"SecureString","Value":%[1]q,"Version":2,"LastModifiedDate":1.7e9}]}`, fakeCiphertext)
	}
	return 400, `{"__type":"ValidationException","message":"unexpected call"}`
}

func TestDescribeNeverExposesCiphertext(t *testing.T) {
	m := openDescribe(t, newFakeAWSModel(t, "ssm", secureStringHandler), cache.CacheEntry{Name: "/a", Type: "SecureString", Version: 2})
	if m.state.DescribeValue != "" || m.state.DescribeValueLoaded {
		t.Fatalf("undecrypted value stored: %q (loaded=%v)", m.state.DescribeValue, m.state.DescribeValueLoaded)
	}
	if strings.Contains(m.View(), "Loading...") {
		t.Fatal("masked view claims the value is still loading")
	}

	m = runKey(t, m, 'x')
	view := m.View()
	if strings.Contains(view, fakeCiphertext) || !strings.Contains(view, "plaintext-v2") {
		t.Fatalf("unmasking did not show the decrypted value; DescribeValue=%q", m.state.DescribeValue)
	}
}

func TestDescribeUnmaskedDuringLoadFetchesValue(t *testing.T) {
	m := newFakeAWSModel(t, "ssm", secureStringHandler)
	m = updateModel(t, m, entriesLoadedMsg{entries: []cache.CacheEntry{{Name: "/a", Type: "SecureString"}}})
	got, load := m.Update(keyRune('d'))
	m = updateModel(t, got.(Model), keyRune('x'))

	got, fetch := m.Update(load())
	if fetch == nil {
		t.Fatal("no value fetch issued for an already unmasked view")
	}
	m = updateModel(t, got.(Model), fetch())
	if m.state.DescribeValue != "plaintext-v2" {
		t.Fatalf("DescribeValue = %q, want the plaintext", m.state.DescribeValue)
	}
}

func TestDescribeCopyFetchesPlaintextOfSelectedVersion(t *testing.T) {
	m := openDescribe(t, newFakeAWSModel(t, "ssm", secureStringHandler), cache.CacheEntry{Name: "/a", Type: "SecureString", Version: 2})
	for index, want := range []string{"plaintext-v2", "plaintext-v1"} {
		m.state.HistoryIndex = index
		_, cmd := m.Update(keyRune('c'))
		if cmd == nil {
			t.Fatal("copy did nothing")
		}
		// The message is inspected rather than delivered, so that the test
		// never touches the system clipboard.
		if msg, ok := cmd().(copyValueReadyMsg); !ok || msg.value != want {
			t.Fatalf("copy of history entry %d produced %#v, want %q", index, msg, want)
		}
	}
}

func TestDescribeKeepsPlaintextTypesWithoutDecryption(t *testing.T) {
	handler := func(target string, _ []byte) (int, string) {
		parameter := `{"Name":"/a","Type":"String","Value":"plain","Version":1,"LastModifiedDate":1.7e9}`
		if target == "AmazonSSM.GetParameter" {
			return 200, `{"Parameter":` + parameter + `}`
		}
		return 200, `{"Parameters":[` + parameter + `]}`
	}
	m := openDescribe(t, newFakeAWSModel(t, "ssm", handler), cache.CacheEntry{Name: "/a", Type: "String", Version: 1})
	if !m.state.DescribeValueLoaded || m.state.DescribeValue != "plain" {
		t.Fatalf("String value dropped: %q (loaded=%v)", m.state.DescribeValue, m.state.DescribeValueLoaded)
	}
}

func TestDescribeFailedVersionLoadLeavesNoPlaceholder(t *testing.T) {
	failing := false
	handler := func(target string, body []byte) (int, string) {
		if failing {
			return 400, `{"__type":"AccessDeniedException","message":"denied"}`
		}
		return secureStringHandler(target, body)
	}
	m := openDescribe(t, newFakeAWSModel(t, "ssm", handler), cache.CacheEntry{Name: "/a", Type: "SecureString", Version: 2})

	failing = true
	m = runKey(t, m, 'x')
	if m.state.DescribeValue != "" || m.state.DescribeValueLoaded || m.state.DescribeValueLoading {
		t.Fatalf("failed load left value=%q loaded=%v loading=%v", m.state.DescribeValue, m.state.DescribeValueLoaded, m.state.DescribeValueLoading)
	}

	failing = false
	m = runKey(t, runKey(t, m, 'x'), 'x')
	if m.state.DescribeValue != "plaintext-v2" {
		t.Fatalf("retry after a failed load gave %q", m.state.DescribeValue)
	}
}

func TestDescribeSecretsManagerUnmaskAndCopy(t *testing.T) {
	handler := func(target string, _ []byte) (int, string) {
		if target != "secretsmanager.GetSecretValue" {
			return 400, `{"__type":"ValidationException","message":"unexpected call"}`
		}
		return 200, `{"Name":"app/db","SecretString":"sm-plaintext","VersionId":"abc","CreatedDate":1.7e9}`
	}
	m := openDescribe(t, newFakeAWSModel(t, "secretsmanager", handler), cache.CacheEntry{Name: "app/db", Type: "Secret"})

	_, cmd := m.Update(keyRune('c'))
	if cmd == nil {
		t.Fatal("copy did nothing")
	}
	if msg, ok := cmd().(copyValueReadyMsg); !ok || msg.value != "sm-plaintext" {
		t.Fatalf("copy produced %#v", msg)
	}
	m = runKey(t, m, 'x')
	if m.state.DescribeValue != "sm-plaintext" {
		t.Fatalf("unmasking gave %q", m.state.DescribeValue)
	}
}

func TestSelectingVersionDecryptsOnlyThatVersion(t *testing.T) {
	var decrypted []string
	handler := func(target string, body []byte) (int, string) {
		var in struct {
			Name           string
			WithDecryption bool
		}
		_ = json.Unmarshal(body, &in)
		if target == "AmazonSSM.GetParameter" && in.WithDecryption {
			decrypted = append(decrypted, in.Name)
		}
		return secureStringHandler(target, body)
	}
	m := openDescribe(t, newFakeAWSModel(t, "ssm", handler), cache.CacheEntry{Name: "/a", Type: "SecureString", Version: 2})

	m = runKey(t, m, 'x')
	if len(decrypted) != 1 || decrypted[0] != "/a:2" {
		t.Fatalf("unmasking v2 decrypted %v, want only /a:2", decrypted)
	}
	got, cmd := m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = updateModel(t, got.(Model), cmd())
	if len(decrypted) != 2 || decrypted[1] != "/a:1" || m.state.DescribeValue != "plaintext-v1" {
		t.Fatalf("selecting v1 decrypted %v and shows %q", decrypted, m.state.DescribeValue)
	}
}

func TestLateVersionFailureDoesNotDisturbSelectedVersion(t *testing.T) {
	m := Model{state: State{
		Mode: ViewModeDescribe, DescribeParamName: "/a", DescribeGeneration: 1, DescribeValueLoading: true,
		DescribeHistory: []HistoryEntry{{Version: 2}, {Version: 1}}, HistoryIndex: 1,
	}}
	got, cmd := m.Update(versionValueLoadedMsg{name: "/a", generation: 1, version: 2, err: errors.New("denied")})
	if cmd != nil || !got.(Model).state.DescribeValueLoading {
		t.Fatal("a failure of another version stopped the selected version's loading state")
	}
}
