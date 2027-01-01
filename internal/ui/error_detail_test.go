package ui

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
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

// longErrorModel shows an IAM denial on a list of 100 parameters.
func longErrorModel(t *testing.T, width, height int) (Model, tea.Cmd) {
	t.Helper()
	m := Model{ready: true, state: State{Width: width, Height: height, SortAscending: true, DescribeEntry: &cache.CacheEntry{Name: "/a"}, DescribeHistory: []HistoryEntry{{Version: 1}}, ExpandedPaths: map[string]bool{}}}
	for i := range 100 {
		m.state.Entries = append(m.state.Entries, cache.CacheEntry{Name: fmt.Sprintf("/p%02d", i), Type: "String"})
	}
	m.filterEntries()
	got, cmd := m.Update(errorMsg("Load failed: " + errorDetail(fakeAPIError{"AccessDeniedException", iamDenial})))
	return got.(Model), cmd
}

func TestLongErrorIsWrappedToFit(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {60, 24}, {120, 40}} {
		width, height := size[0], size[1]
		m, _ := longErrorModel(t, width, height)
		for _, mode := range []ViewMode{ViewModeList, ViewModeTree, ViewModeDescribe} {
			m.state.Mode = mode
			m.filterEntries()
			view := m.View()
			if got := lipgloss.Height(view); got != height {
				t.Errorf("%dx%d mode %d: view has %d lines", width, height, mode, got)
			}
			_, shown, _ := strings.Cut(view, "✗ ")
			lines := strings.Split(shown, "\n")
			for _, line := range lines[:len(lines)-1] { // without the help line
				if lipgloss.Width(line) > width {
					t.Errorf("%dx%d mode %d: error line %q is too wide", width, height, mode, line)
				}
			}
			// Wrapping may split the ARN, so compare without white space.
			compact := strings.Join(strings.Fields(shown), "")
			for _, want := range []string{"ssm:GetParameteronarn:aws:ssm:eu-west-1:111111111111:parameter/a", "assumed-role/reader/me)"} {
				if !strings.Contains(compact, want) {
					t.Errorf("%dx%d mode %d: error does not show %q", width, height, mode, want)
				}
			}
		}
	}
}

func TestVeryLongErrorLeavesRoomForTheView(t *testing.T) {
	for _, height := range []int{17, 20, 24, 50} {
		m := Model{ready: true, state: State{Width: 80, Height: height, ErrorMessage: strings.Repeat("long ", 500), DescribeEntry: &cache.CacheEntry{Name: "/a"}, DescribeHistory: []HistoryEntry{{Version: 1}}}}
		for _, mode := range []ViewMode{ViewModeList, ViewModeDescribe} {
			m.state.Mode = mode
			if view := m.View(); lipgloss.Height(view) != height || !strings.Contains(view, "…") {
				t.Errorf("height %d mode %d: view has %d lines", height, mode, lipgloss.Height(view))
			}
		}
	}
}

func TestLongErrorStaysUntilKeyPress(t *testing.T) {
	m, cmd := longErrorModel(t, 80, 24)
	if cmd != nil {
		t.Error("a long error is scheduled to clear")
	}
	// A timer left over from an earlier message must not clear it either.
	m = updateModel(t, m, clearStatusMsg{})
	if m.state.ErrorMessage == "" {
		t.Fatal("a long error was cleared by a timer")
	}
	m = updateModel(t, m, tea.KeyMsg{Type: tea.KeyDown})
	if m.state.ErrorMessage != "" || m.state.SelectedIndex != 1 {
		t.Errorf("after a key press: error = %q, row = %d; want no error and the key to work", m.state.ErrorMessage, m.state.SelectedIndex)
	}

	got, cmd := m.Update(errorMsg("short"))
	if cmd == nil || updateModel(t, got.(Model), clearStatusMsg{}).state.ErrorMessage != "" {
		t.Error("a short error no longer clears by itself")
	}
}

func TestLongErrorKeepsSelectionVisible(t *testing.T) {
	m, _ := longErrorModel(t, 80, 24)
	m = updateModel(t, m, tea.KeyMsg{Type: tea.KeyHome}) // dismisses the error
	for range m.visibleRows() - 1 {
		m = updateModel(t, m, tea.KeyMsg{Type: tea.KeyDown})
	}
	selected := m.getSelectedEntry().Name
	m = updateModel(t, m, errorMsg(strings.Repeat("long ", 60)))
	if !strings.Contains(m.View(), selected) {
		t.Errorf("the error hides the selected entry %s", selected)
	}
}
