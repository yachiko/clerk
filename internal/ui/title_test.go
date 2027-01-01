package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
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
