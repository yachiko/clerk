package ui

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/yachiko/clerk/internal/cache"
)

type fakeAPIError struct{ code, message string }

func (e fakeAPIError) Error() string        { return "api error " + e.code + ": " + e.message }
func (e fakeAPIError) ErrorCode() string    { return e.code }
func (e fakeAPIError) ErrorMessage() string { return e.message }

const iamDenial = "User: arn:aws:sts::111111111111:assumed-role/reader/me is not authorized to perform: ssm:GetParameter on resource: arn:aws:ssm:eu-west-1:111111111111:parameter/a because no identity-based policy allows the ssm:GetParameter action"

func TestErrorDetail(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"IAM denial leads with action and resource", fakeAPIError{"AccessDeniedException", iamDenial},
			"AccessDeniedException: not authorized: ssm:GetParameter on arn:aws:ssm:eu-west-1:111111111111:parameter/a because no identity-based policy allows the ssm:GetParameter action (User: arn:aws:sts::111111111111:assumed-role/reader/me)"},
		{"expired token gets a hint", fakeAPIError{"ExpiredTokenException", "The security token included in the request is expired"},
			"ExpiredTokenException: The security token included in the request is expired (renew your AWS credentials and restart clerk)"},
		{"API error without a message", fakeAPIError{"ParameterNotFound", ""}, "ParameterNotFound"},
		{"network error", &url.Error{Op: "Post", URL: "https://ssm.example/", Err: errors.New("dial tcp: no such host")}, "cannot reach AWS: dial tcp: no such host"},
		{"no credentials", fmt.Errorf("get credentials: failed to refresh cached credentials, no EC2 IMDS role found, %w", &url.Error{Op: "Put", URL: "http://169.254.169.254/", Err: errors.New("timeout")}), "no AWS credentials found"},
		{"other errors stay intact on one line", errors.New("authorization cache\n  is corrupt"), "authorization cache is corrupt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := errorDetail(fmt.Errorf("failed to get parameter: %w", tt.err)); got != tt.want && got != "failed to get parameter: "+tt.want {
				t.Errorf("errorDetail() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDescribeAndCopyShowDeniedAction(t *testing.T) {
	m := newFakeAWSModel(t, "ssm", func(string, []byte) (int, string) {
		return 400, fmt.Sprintf(`{"__type":"AccessDeniedException","message":%q}`, iamDenial)
	})
	failed, ok := m.loadDescribe("/a", 1)().(describeLoadFailedMsg)
	if !ok || !strings.Contains(failed.text, "ssm:GetParameter on arn:aws:ssm") {
		t.Errorf("describe error = %q", failed.text)
	}
	copyErr, ok := m.copySecret("/a")().(errorMsg)
	if !ok || !strings.Contains(string(copyErr), "ssm:GetParameter on arn:aws:ssm") {
		t.Errorf("copy error = %q", copyErr)
	}
}

func TestFailedRefreshWithCachedEntriesShowsReason(t *testing.T) {
	m := Model{state: State{Entries: []cache.CacheEntry{{Name: "/a"}}, StatusMessage: "Refreshing cache in background..."}}
	got, cmd := m.Update(backgroundRefreshCompleteMsg{err: fakeAPIError{"ThrottlingException", "Rate exceeded"}})
	if cmd == nil {
		t.Fatal("no message shown")
	}
	m = updateModel(t, got.(Model), cmd())
	for _, want := range []string{"cached parameters", "ThrottlingException: Rate exceeded"} {
		if !strings.Contains(m.state.ErrorMessage, want) {
			t.Errorf("ErrorMessage = %q, want it to contain %q", m.state.ErrorMessage, want)
		}
	}
}

func TestLongErrorsStayOnOneLine(t *testing.T) {
	m := Model{ready: true, state: State{Width: 80, Height: 24, ErrorMessage: strings.Repeat("long ", 60)}}
	for _, mode := range []ViewMode{ViewModeList, ViewModeDescribe} {
		m.state.Mode, m.state.DescribeEntry = mode, &cache.CacheEntry{Name: "/a"}
		for _, line := range strings.Split(m.View(), "\n") {
			if strings.Contains(line, "long") && (lipgloss.Width(line) > 80 || !strings.Contains(line, "…")) {
				t.Errorf("mode %d: error line is %d columns wide", mode, lipgloss.Width(line))
			}
		}
	}
}
