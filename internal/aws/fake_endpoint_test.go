package aws

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const fakeCallerARN = "arn:aws:sts::123456789012:assumed-role/deploy/session"

// fakeCall is one SSM request received by fakeAWS.
type fakeCall struct {
	operation string
	input     map[string]any
}

// fakeAWS answers the STS operations clerk uses and the container credentials
// endpoint at /container, and delegates SSM operations to respond,
// which returns an HTTP status and a JSON-encodable body.
type fakeAWS struct {
	respond func(operation string, input map[string]any) (int, any)
	// denySTS makes GetCallerIdentity fail.
	denySTS bool

	mu       sync.Mutex
	calls    []fakeCall
	stsCalls int
	// webIdentity holds the last AssumeRoleWithWebIdentity request.
	webIdentity url.Values
}

// startFakeAWS serves fake on a local endpoint and points the SDK at it, with
// the rest of the AWS environment cleared.
func startFakeAWS(fake *fakeAWS) {
	server := httptest.NewServer(fake)
	DeferCleanup(server.Close)
	for _, entry := range os.Environ() {
		if key, _, _ := strings.Cut(entry, "="); strings.HasPrefix(key, "AWS_") {
			GinkgoT().Setenv(key, "")
		}
	}
	for key, value := range map[string]string{
		"AWS_CONFIG_FILE":             os.DevNull,
		"AWS_SHARED_CREDENTIALS_FILE": os.DevNull,
		"AWS_EC2_METADATA_DISABLED":   "true",
		"AWS_ENDPOINT_URL":            server.URL,
		"AWS_REGION":                  "eu-central-1",
		"AWS_ACCESS_KEY_ID":           "ENVKEY",
		"AWS_SECRET_ACCESS_KEY":       "envsecret",
		"AWS_SESSION_TOKEN":           "envtoken",
	} {
		GinkgoT().Setenv(key, value)
	}
}

func (f *fakeAWS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer GinkgoRecover()
	if r.URL.Path == "/container" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"AccessKeyId":"CONTAINERKEY","SecretAccessKey":"secret","Token":"token","Expiration":"2099-01-01T00:00:00Z"}`)
		return
	}
	target := r.Header.Get("X-Amz-Target")
	if target == "" {
		Expect(r.ParseForm()).To(Succeed())
		if r.PostForm.Get("Action") == "AssumeRoleWithWebIdentity" {
			f.mu.Lock()
			f.webIdentity = r.PostForm
			f.mu.Unlock()
			w.Header().Set("Content-Type", "text/xml")
			_, _ = io.WriteString(w, `<AssumeRoleWithWebIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><AssumeRoleWithWebIdentityResult><Credentials><AccessKeyId>WEBKEY</AccessKeyId><SecretAccessKey>websecret</SecretAccessKey><SessionToken>webtoken</SessionToken><Expiration>2099-01-01T00:00:00Z</Expiration></Credentials></AssumeRoleWithWebIdentityResult></AssumeRoleWithWebIdentityResponse>`)
			return
		}
		f.mu.Lock()
		f.stsCalls++
		f.mu.Unlock()
		w.Header().Set("Content-Type", "text/xml")
		if f.denySTS {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `<ErrorResponse><Error><Code>AccessDenied</Code><Message>denied</Message></Error></ErrorResponse>`)
			return
		}
		_, _ = fmt.Fprintf(w, `<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult><Arn>%s</Arn><UserId>AROAEXAMPLE:session</UserId><Account>123456789012</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`, fakeCallerARN)
		return
	}

	body, err := io.ReadAll(r.Body)
	Expect(err).NotTo(HaveOccurred())
	input := map[string]any{}
	Expect(json.Unmarshal(body, &input)).To(Succeed())
	operation := strings.TrimPrefix(target, "AmazonSSM.")
	f.mu.Lock()
	f.calls = append(f.calls, fakeCall{operation: operation, input: input})
	f.mu.Unlock()

	status, output := f.respond(operation, input)
	w.Header().Set("Content-Type", "application/x-amz-json-1.1")
	w.WriteHeader(status)
	Expect(json.NewEncoder(w).Encode(output)).To(Succeed())
}
