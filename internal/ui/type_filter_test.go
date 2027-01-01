package ui

import (
	"strings"
	"testing"

	"github.com/yachiko/clerk/internal/cache"
)

func TestTypeFilterDependsOnBackend(t *testing.T) {
	tests := []struct {
		backend, entryType string
		want               FilterType
	}{
		{"ssm", "SecureString", FilterSecureString},
		{"secretsmanager", "Secret", FilterAll},
	}
	for _, tt := range tests {
		t.Run(tt.backend, func(t *testing.T) {
			m := newFakeAWSModel(t, tt.backend, func(string, []byte) (int, string) { return 200, `{}` })
			m.state.Width = 200
			m = updateModel(t, m, entriesLoadedMsg{entries: []cache.CacheEntry{{Name: "app/db", Type: tt.entryType}}})

			available := tt.want != FilterAll
			if got := strings.Contains(m.View(), ":filter"); got != available {
				t.Errorf("help advertises the filter = %v, want %v", got, available)
			}
			m = runKey(t, m, 'f')
			if m.state.FilterType != tt.want || len(m.state.FilteredItems) != 1 {
				t.Errorf("filter = %v with %d visible entries", m.state.FilterType, len(m.state.FilteredItems))
			}
			if got := m.state.StatusMessage != ""; got == available {
				t.Errorf("StatusMessage = %q", m.state.StatusMessage)
			}
		})
	}
}
