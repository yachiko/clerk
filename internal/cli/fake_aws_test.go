package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	"github.com/yachiko/clerk/internal/testutil"
)

// fakeAWS answers the AWS calls of a command run in a test. It knows the
// caller's identity; handlers provide the SSM operations by name. A nil result
// is answered as ParameterNotFound.
type fakeAWS struct {
	mu       sync.Mutex
	calls    []string
	handlers map[string]func(input map[string]any) any
	// hangIdentity leaves the identity request unanswered until it is cancelled.
	hangIdentity bool
}

// startFakeAWS points the SDK at a fake server, with an isolated home.
func startFakeAWS(handlers map[string]func(input map[string]any) any) *fakeAWS {
	GinkgoHelper()
	f := &fakeAWS{handlers: handlers}
	server := httptest.NewServer(f)
	DeferCleanup(server.Close)

	home := testutil.IsolateHome(GinkgoT())
	for key, value := range map[string]string{
		"USERPROFILE": home, "AWS_ENDPOINT_URL": server.URL, "AWS_REGION": "us-east-1",
		"AWS_ACCESS_KEY_ID": "testing", "AWS_SECRET_ACCESS_KEY": "testing", "AWS_SESSION_TOKEN": "",
		"AWS_PROFILE": "", "AWS_CONFIG_FILE": "", "AWS_SHARED_CREDENTIALS_FILE": "",
	} {
		testutil.SetEnv(GinkgoT(), key, value)
	}
	return f
}

func (f *fakeAWS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, operation, isSSM := strings.Cut(r.Header.Get("X-Amz-Target"), ".")
	if !isSSM {
		if f.hangIdentity {
			// The server notices a cancelled request only once the body is read.
			_, _ = io.Copy(io.Discard, r.Body)
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return
		}
		w.Header().Set("Content-Type", "text/xml")
		_, _ = io.WriteString(w, `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`)
		return
	}
	var input map[string]any
	_ = json.NewDecoder(r.Body).Decode(&input)

	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, operation)
	w.Header().Set("Content-Type", "application/x-amz-json-1.1")
	var result any
	if handler := f.handlers[operation]; handler != nil {
		result = handler(input)
	}
	if result == nil {
		w.WriteHeader(http.StatusBadRequest)
		result = map[string]any{"__type": "ParameterNotFound"}
	}
	_ = json.NewEncoder(w).Encode(result)
}

// operations returns the SSM operations called so far.
func (f *fakeAWS) operations() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// runClerk runs a command line in this process and returns its error. Flag
// values live in package variables; building new commands sets them back to
// their defaults for the specs that follow.
func runClerk(args ...string) error {
	defer NewRootCommand("test", "", "")
	root := NewRootCommand("test", "", "")
	root.SetArgs(args)
	return root.Execute()
}
