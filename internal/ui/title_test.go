package ui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/yachiko/clerk/internal/aws"
	"github.com/yachiko/clerk/internal/cache"
)

func TestTitleBarShowsAWSContext(t *testing.T) {
	for _, backend := range []string{"ssm", "secretsmanager"} {
		m := newFakeAWSModel(t, backend, func(string, []byte) (int, string) { return 200, `{}` })
		m.state.DescribeEntry = &cache.CacheEntry{Name: "/a"}
		for _, mode := range []ViewMode{ViewModeList, ViewModeTree, ViewModeDescribe} {
			m.state.Mode = mode
			title, _, _ := strings.Cut(m.View(), "\n")
			if want := "111111111111 | eu-west-1 | " + backend; !strings.Contains(title, want) {
				t.Errorf("mode %d: title %q does not contain %q", mode, title, want)
			}
		}
	}
}

func TestTitleBarFitsAnyWidth(t *testing.T) {
	m := newFakeAWSModel(t, "ssm", func(string, []byte) (int, string) { return 200, `{}` })
	const title = " CLERK - LIST "
	for width := 0; width <= 120; width++ {
		m.state.Width = width
		bar := m.renderTitleBar(title)
		if want := max(width, len(title)+titleStyle.GetHorizontalPadding()); lipgloss.Width(bar) != want {
			t.Errorf("width %d: title bar is %d columns wide, want %d", width, lipgloss.Width(bar), want)
		}
	}
	m.state.Width = 30
	if bar := m.renderTitleBar(title); !strings.Contains(bar, "111111111111") || !strings.Contains(bar, "…") {
		t.Errorf("narrow title = %q, want the account ID and an ellipsis", bar)
	}
}

func TestTitleBarWithoutClient(t *testing.T) {
	m := Model{state: State{Width: 40}}
	if got := strings.TrimSpace(m.renderTitleBar(" DESCRIBE ")); got != "DESCRIBE" {
		t.Errorf("title = %q", got)
	}
}

// clientActingAs returns a client whose identity has the given ARN, and a
// counter of the identity lookups it has made.
func clientActingAs(t *testing.T, arn string) (*aws.Client, *atomic.Int32) {
	t.Helper()
	// For its isolated AWS environment; only the endpoint differs here.
	newFakeAWSModel(t, "ssm", func(string, []byte) (int, string) { return 200, `{}` })
	lookups := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		lookups.Add(1)
		w.Header().Set("Content-Type", "text/xml")
		_, _ = fmt.Fprintf(w, `<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult><Arn>%s</Arn><UserId>X</UserId><Account>111111111111</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`, arn)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("AWS_ENDPOINT_URL", srv.URL)
	t.Setenv("AWS_ENDPOINT_URL_STS", srv.URL)
	client, err := aws.NewClient(context.Background(), aws.ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return client, lookups
}

func TestCallerLabel(t *testing.T) {
	for arn, want := range map[string]string{
		"arn:aws:sts::111111111111:assumed-role/Deployer/session-1": "Deployer",
		"arn:aws-cn:sts::111111111111:assumed-role/Deployer/a@b.c":  "Deployer",
		"arn:aws:iam::111111111111:user/alice":                      "user/alice",
		"arn:aws:iam::111111111111:user/team/ops/alice":             "user/alice",
		"arn:aws:iam::111111111111:root":                            "root",
		"arn:aws:sts::111111111111:federated-user/bob":              "federated-user/bob",
		"arn:aws:sts::111111111111:assumed-role":                    "assumed-role",
		"not an arn":                                                "not an arn",
		"":                                                          "",
	} {
		if got := callerLabel(arn); got != want {
			t.Errorf("callerLabel(%q) = %q, want %q", arn, got, want)
		}
	}
}

func TestTitleBarShowsRoleWithoutExtraLookup(t *testing.T) {
	client, lookups := clientActingAs(t, "arn:aws:sts::111111111111:assumed-role/Deployer/session-1")
	m := Model{client: client, ready: true, state: State{Width: 120, Height: 40, DescribeEntry: &cache.CacheEntry{Name: "/a"}}}
	for _, mode := range []ViewMode{ViewModeList, ViewModeTree, ViewModeDescribe} {
		m.state.Mode = mode
		title, _, _ := strings.Cut(m.View(), "\n")
		if want := "111111111111 | eu-west-1 | ssm | Deployer"; !strings.Contains(title, want) {
			t.Errorf("mode %d: title %q does not contain %q", mode, title, want)
		}
	}
	if got := lookups.Load(); got != 1 {
		t.Errorf("identity was looked up %d times, want once", got)
	}
}

func TestTitleBarGivesUpRoleFirst(t *testing.T) {
	const role = "AWSReservedSSO_AdministratorAccess_0123456789abcdef"
	client, _ := clientActingAs(t, "arn:aws:sts::111111111111:assumed-role/"+role+"/me")
	m := Model{client: client}
	const title = " CLERK - LIST "
	const others = "111111111111 | eu-west-1 | ssm"
	shortened := false
	for width := 0; width <= 140; width++ {
		m.state.Width = width
		bar := m.renderTitleBar(title)
		if want := max(width, len(title)+titleStyle.GetHorizontalPadding()); lipgloss.Width(bar) != want {
			t.Errorf("width %d: title bar is %d columns wide, want %d", width, lipgloss.Width(bar), want)
		}
		if strings.Contains(bar, "AWSR") && !strings.Contains(bar, others) {
			t.Errorf("width %d: role shown at the expense of other fields: %q", width, bar)
		}
		shortened = shortened || strings.Contains(bar, others+" | AWSReserved") && strings.Contains(bar, "…")
	}
	if !shortened {
		t.Error("the role is never shortened to fit")
	}
	if bar := m.renderTitleBar(title); !strings.Contains(bar, others+" | "+role) {
		t.Errorf("wide title %q does not show the whole role", bar)
	}
}
