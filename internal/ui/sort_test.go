package ui

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/yachiko/clerk/internal/cache"
)

func entryNames(entries []cache.CacheEntry) []string {
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name
	}
	return names
}

func TestSortOrders(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC) }
	entries := []cache.CacheEntry{
		{Name: "/d", Version: 2, LastModifiedDate: day(1)},
		{Name: "/b", Version: 1, LastModifiedDate: day(3)},
		{Name: "/c", Version: 2, LastModifiedDate: day(2)},
		{Name: "/a", Version: 3, LastModifiedDate: day(2)},
	}
	original := entryNames(entries)
	tests := []struct {
		name      string
		sortType  SortType
		ascending bool
		want      []string
	}{
		{"name ascending", SortByName, true, []string{"/a", "/b", "/c", "/d"}},
		{"name descending", SortByName, false, []string{"/d", "/c", "/b", "/a"}},
		{"modified ascending", SortByModified, true, []string{"/d", "/a", "/c", "/b"}},
		{"modified descending", SortByModified, false, []string{"/b", "/a", "/c", "/d"}},
		{"version ascending", SortByVersion, true, []string{"/b", "/c", "/d", "/a"}},
		{"version descending", SortByVersion, false, []string{"/a", "/c", "/d", "/b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := Model{state: State{Entries: slices.Clone(entries), SortType: tt.sortType, SortAscending: tt.ascending}}
			m.filterEntries()
			if got := entryNames(m.state.FilteredItems); !slices.Equal(got, tt.want) {
				t.Errorf("order = %v, want %v", got, tt.want)
			}
			if got := entryNames(m.state.Entries); !slices.Equal(got, original) {
				t.Errorf("sorting reordered Entries to %v", got)
			}
		})
	}
}

func TestSortKeyKeepsTreeEntriesMatched(t *testing.T) {
	m := Model{state: State{Mode: ViewModeTree, SortType: SortByName, SortAscending: true, Height: 40, ExpandedPaths: map[string]bool{}}}
	m.state.Entries = []cache.CacheEntry{{Name: "a", Version: 1}, {Name: "b", Version: 2}, {Name: "c", Version: 3}}
	m.filterEntries()
	m = updateModel(t, m, keyRune('S'))
	for _, node := range m.state.TreeNodes {
		if node.Entry == nil || node.Entry.Name != node.Path {
			t.Fatalf("tree node %q points at entry %v", node.Path, node.Entry)
		}
	}
}

func BenchmarkFilterEntries(b *testing.B) {
	for _, n := range []int{5000, 20000} {
		entries := make([]cache.CacheEntry, n)
		for i := range entries {
			entries[i] = cache.CacheEntry{Name: fmt.Sprintf("/app/%05d/service/%d/key", (i*7919)%n, i), Type: "SecureString", Version: int64(i % 9)}
		}
		b.Run(fmt.Sprintf("entries=%d", n), func(b *testing.B) {
			m := Model{state: State{Entries: entries, SearchQuery: "/app", SortType: SortByName, SortAscending: true, Height: 40}}
			for b.Loop() {
				m.filterEntries()
			}
		})
	}
}
