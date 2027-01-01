// Package fakeaws serves the AWS operations clerk uses from a local endpoint,
// so tests can run real SDK clients without reaching AWS. Only tests may import
// it.
package fakeaws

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
	"time"

	"github.com/yachiko/clerk/internal/testutil"
)

// Defaults for the identity and environment of a Server.
const (
	AccountID = "123456789012"
	CallerARN = "arn:aws:sts::123456789012:assumed-role/deploy/session"
	Region    = "us-east-1"
)

// Static credentials that Start puts into the environment.
const (
	AccessKeyID     = "ENVKEY"
	SecretAccessKey = "envsecret"
	SessionToken    = "envtoken"
)

// Credentials the server hands out: by AssumeRoleWithWebIdentity, and at
// ContainerPath in the format of the container credentials endpoint.
const (
	WebIdentityAccessKeyID = "WEBKEY"
	ContainerAccessKeyID   = "CONTAINERKEY"
	ContainerPath          = "/container"
)

// Request is one SSM or Secrets Manager request.
type Request struct {
	// Target is the X-Amz-Target header, such as AmazonSSM.GetParameter, and
	// Operation its last part.
	Target, Operation string
	// AccessKey and Region are those the request was signed for.
	AccessKey, Region string
	Body              []byte
	// Input is the decoded Body.
	Input map[string]any
}

// Responder answers a request with an HTTP status and a body, which is encoded
// as JSON unless it is a []byte. It can be called concurrently.
type Responder func(Request) (int, any)

// Server is a fake AWS endpoint. The zero value identifies the caller and
// rejects every other operation. Fields may be changed between requests.
type Server struct {
	Respond Responder
	// AccountID, CallerARN and Region replace the defaults above.
	AccountID, CallerARN, Region string
	// DenyIdentity makes GetCallerIdentity fail. HangIdentity leaves it
	// unanswered until the client gives up.
	DenyIdentity, HangIdentity bool

	mu            sync.Mutex
	requests      []Request
	identityCalls int
	webIdentity   url.Values
}

// Start serves s until the test ends and points the SDK at it, in an otherwise
// empty AWS environment with a temporary home directory.
//
// The SDK ignores AWS_ENDPOINT_URL when it resolves web identity credentials
// for AWS_PROFILE itself, so a test of that case would call real AWS.
func Start(t testutil.T, s *Server) *Server {
	t.Helper()
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)

	ClearEnv(t)
	home := testutil.IsolateHome(t)
	for key, value := range map[string]string{
		"USERPROFILE": home,
		// The SDK computes its default paths at init, so HOME is not enough.
		"AWS_CONFIG_FILE":             os.DevNull,
		"AWS_SHARED_CREDENTIALS_FILE": os.DevNull,
		"AWS_ENDPOINT_URL":            server.URL,
		"AWS_REGION":                  orDefault(s.Region, Region),
		"AWS_ACCESS_KEY_ID":           AccessKeyID,
		"AWS_SECRET_ACCESS_KEY":       SecretAccessKey,
		"AWS_SESSION_TOKEN":           SessionToken,
	} {
		testutil.SetEnv(t, key, value)
	}
	return s
}

// ClearEnv isolates a test from the developer's AWS environment variables and
// from the instance metadata service.
func ClearEnv(t testutil.T) {
	t.Helper()
	for _, entry := range os.Environ() {
		if key, _, _ := strings.Cut(entry, "="); strings.HasPrefix(key, "AWS_") {
			testutil.SetEnv(t, key, "")
		}
	}
	testutil.SetEnv(t, "AWS_EC2_METADATA_DISABLED", "true")
}

// Error is the answer of a failed operation, for use in a Responder.
func Error(code string) (int, any) {
	return http.StatusBadRequest, map[string]any{"__type": code}
}

// Handlers returns a Responder that looks the operation up by name. A missing
// handler or a nil result is answered as ParameterNotFound. Handlers run one at
// a time, so they can share state.
func Handlers(handlers map[string]func(input map[string]any) any) Responder {
	var mu sync.Mutex
	return func(r Request) (int, any) {
		mu.Lock()
		defer mu.Unlock()
		if handler := handlers[r.Operation]; handler != nil {
			if result := handler(r.Input); result != nil {
				return http.StatusOK, result
			}
		}
		return Error("ParameterNotFound")
	}
}

// Requests returns the SSM and Secrets Manager requests received so far.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

// Operations returns the operation names of Requests.
func (s *Server) Operations() []string {
	var operations []string
	for _, r := range s.Requests() {
		operations = append(operations, r.Operation)
	}
	return operations
}

// IdentityCalls returns the number of GetCallerIdentity requests so far.
func (s *Server) IdentityCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.identityCalls
}

// WebIdentity returns the parameters of the last AssumeRoleWithWebIdentity
// request, or nil.
func (s *Server) WebIdentity() url.Values {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.webIdentity
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == ContainerPath:
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"AccessKeyId":%q,"SecretAccessKey":"secret","Token":"token","Expiration":"2099-01-01T00:00:00Z"}`, ContainerAccessKeyID)
	case r.Header.Get("X-Amz-Target") != "":
		s.serveJSON(w, r)
	default:
		s.serveSTS(w, r)
	}
}

func (s *Server) serveJSON(w http.ResponseWriter, r *http.Request) {
	request := Request{Target: r.Header.Get("X-Amz-Target")}
	request.Operation = request.Target[strings.LastIndex(request.Target, ".")+1:]
	request.AccessKey, request.Region = signedFor(r)
	var err error
	if request.Body, err = io.ReadAll(r.Body); err == nil {
		err = json.Unmarshal(request.Body, &request.Input)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.requests = append(s.requests, request)
	s.mu.Unlock()

	status, output := Error("UnknownOperationException")
	if s.Respond != nil {
		status, output = s.Respond(request)
	}
	body, ok := output.([]byte)
	if !ok {
		if body, err = json.Marshal(output); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set("Content-Type", "application/x-amz-json-1.1")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (s *Server) serveSTS(w http.ResponseWriter, r *http.Request) {
	// Reading the body also lets the server notice when the client gives up.
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/xml")
	switch r.PostForm.Get("Action") {
	case "AssumeRoleWithWebIdentity":
		s.mu.Lock()
		s.webIdentity = r.PostForm
		s.mu.Unlock()
		_, _ = fmt.Fprintf(w, `<AssumeRoleWithWebIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><AssumeRoleWithWebIdentityResult><Credentials><AccessKeyId>%s</AccessKeyId><SecretAccessKey>websecret</SecretAccessKey><SessionToken>webtoken</SessionToken><Expiration>2099-01-01T00:00:00Z</Expiration></Credentials></AssumeRoleWithWebIdentityResult></AssumeRoleWithWebIdentityResponse>`, WebIdentityAccessKeyID)
	case "GetCallerIdentity":
		s.serveIdentity(w, r)
	default:
		writeSTSError(w, http.StatusBadRequest, "InvalidAction")
	}
}

func (s *Server) serveIdentity(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.identityCalls++
	s.mu.Unlock()
	if s.HangIdentity {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
		return
	}
	if s.DenyIdentity {
		writeSTSError(w, http.StatusForbidden, "AccessDenied")
		return
	}
	_, _ = fmt.Fprintf(w, `<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult><Arn>%s</Arn><UserId>AROAEXAMPLE:session</UserId><Account>%s</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`,
		orDefault(s.CallerARN, CallerARN), orDefault(s.AccountID, AccountID))
}

func writeSTSError(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<ErrorResponse><Error><Code>%s</Code><Message>fake error</Message></Error></ErrorResponse>`, code)
}

// signedFor reads the access key and region from a Signature Version 4 header:
// "AWS4-HMAC-SHA256 Credential=KEY/DATE/REGION/SERVICE/aws4_request, ...".
func signedFor(r *http.Request) (accessKey, region string) {
	_, credential, _ := strings.Cut(r.Header.Get("Authorization"), "Credential=")
	parts := strings.Split(credential, "/")
	if len(parts) < 3 {
		return "", ""
	}
	return parts[0], parts[2]
}

func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
