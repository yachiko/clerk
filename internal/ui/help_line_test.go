package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/yachiko/clerk/internal/cache"
)

func TestHelpLineFitsTerminalWidth(t *testing.T) {
	views := []struct {
		name string
		mode ViewMode
		at80 string
		all  int // number of hints
	}{
		{"list", ViewModeList, "  ↑↓:navigate  d:describe  e:edit  c:copy  t:tree  r:refresh  /:search  q:quit", 13},
		{"tree", ViewModeTree, "  ↑↓:navigate  d:describe  e:edit  c:copy  space:expand  /:search  q:quit", 13},
		{"describe", ViewModeDescribe, "  x:mask  c:copy-val  e:edit  tab/⇧tab:version  ↑↓:scroll  esc:back  q:quit", 16},
	}
	for _, view := range views {
		t.Run(view.name, func(t *testing.T) {
			m := newFakeAWSModel(t, "ssm", func(string, []byte) (int, string) { return 200, `{}` })
			m.state.Mode = view.mode
			m.state.DescribeEntry = &cache.CacheEntry{Name: "/a", Type: "String"}
			help := func(width int) string {
				m.state.Width = width
				lines := strings.Split(m.View(), "\n")
				return lines[len(lines)-1]
			}

			if got := help(80); got != view.at80 {
				t.Errorf("help at 80 columns = %q, want %q", got, view.at80)
			}
			for width := 20; width <= 200; width += 3 {
				line := help(width)
				if lipgloss.Width(line) > width {
					t.Errorf("help has %d columns on a terminal with %d", lipgloss.Width(line), width)
				}
				if !strings.HasSuffix(line, "  q:quit") {
					t.Errorf("help at %d columns does not show how to quit: %q", width, line)
				}
			}
			if got := strings.Count(help(200), ":"); got != view.all {
				t.Errorf("help at 200 columns has %d hints, want all %d", got, view.all)
			}
		})
	}
}
