package cache

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yachiko/clerk/internal/aws"
)

type refreshFake struct {
	entries []aws.ParameterMetadata
	result  aws.DescribeResult
	err     error
	tags    map[string]string
}

func (f refreshFake) DescribeParametersStream(_ context.Context, out chan<- aws.ParameterMetadata) (aws.DescribeResult, error) {
	defer close(out)
	for _, entry := range f.entries {
		out <- entry
	}
	return f.result, f.err
}

func (f refreshFake) GetParameterTags(context.Context, string) (map[string]string, error) {
	return f.tags, nil
}

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cache.json")
	return &Manager{
		cachePath: path, lockFile: path + ".lock", ttl: time.Hour,
		data: &CacheData{Entries: []CacheEntry{}}, changes: map[string]*CacheEntry{},
	}
}

func TestRefreshDoesNotReplayMutationsThatPredateItsSnapshot(t *testing.T) {
	m := newTestManager(t)
	if err := m.Update(CacheEntry{Name: "/api/key", Version: 1}); err != nil {
		t.Fatal(err)
	}

	client := refreshFake{
		entries: []aws.ParameterMetadata{{Name: "/api/key", Type: "String", Version: 2}},
		result:  aws.DescribeResult{Complete: true},
		tags:    map[string]string{"env": "test"},
	}
	if err := m.Refresh(context.Background(), client, "us-east-1", 1, nil); err != nil {
		t.Fatal(err)
	}
	entry, ok := m.Get("/api/key")
	if !ok || entry.Version != 2 || entry.Tags["env"] != "test" {
		t.Fatalf("refresh was overwritten by a stale mutation: %#v", entry)
	}
}

func TestRefreshWaitsForStreamResultBeforeDeclaringCoverage(t *testing.T) {
	m := newTestManager(t)
	client := refreshFake{
		entries: []aws.ParameterMetadata{{Name: "/one", Type: "String", Version: 1}},
		result:  aws.DescribeResult{Truncated: true},
	}
	if err := m.Refresh(context.Background(), client, "us-east-1", 1, nil); err != nil {
		t.Fatal(err)
	}
	if !m.GetStats().IsExpired {
		t.Fatal("a truncated snapshot must remain expired/incomplete")
	}
}

// gatedRefreshClient holds the stream open until release is closed, so a test
// can change the cache while a refresh is in flight.
type gatedRefreshClient struct {
	refreshFake
	started, release chan struct{}
}

func (c gatedRefreshClient) DescribeParametersStream(ctx context.Context, out chan<- aws.ParameterMetadata) (aws.DescribeResult, error) {
	close(c.started)
	<-c.release
	return c.refreshFake.DescribeParametersStream(ctx, out)
}

func TestUpdateManySurvivesAnInFlightRefresh(t *testing.T) {
	m := newTestManager(t)
	if err := m.UpdateMany([]CacheEntry{{Name: "/one", Version: 1}, {Name: "/two", Version: 1}}); err != nil {
		t.Fatal(err)
	}
	client := gatedRefreshClient{
		refreshFake: refreshFake{
			entries: []aws.ParameterMetadata{{Name: "/one", Version: 1}, {Name: "/two", Version: 2}},
			result:  aws.DescribeResult{Complete: true},
		},
		started: make(chan struct{}), release: make(chan struct{}),
	}
	done := make(chan error, 1)
	go func() { done <- m.Refresh(context.Background(), client, "us-east-1", 2, nil) }()
	<-client.started
	updateErr := m.UpdateMany([]CacheEntry{{Name: "/one", Version: 5}, {Name: "/new", Version: 1}})
	close(client.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if updateErr != nil {
		t.Fatal(updateErr)
	}

	for name, want := range map[string]int64{"/one": 5, "/two": 2, "/new": 1} {
		if entry, ok := m.Get(name); !ok || entry.Version != want {
			t.Errorf("%s: got %#v, want version %d", name, entry, want)
		}
	}
	if got := len(m.GetAll()); got != 3 {
		t.Errorf("got %d entries, want 3", got)
	}
}

func TestRefreshDoesNotReplayUpdateManyThatPredatesItsSnapshot(t *testing.T) {
	m := newTestManager(t)
	if err := m.UpdateMany([]CacheEntry{{Name: "/one", Version: 1}, {Name: "/gone", Version: 1}}); err != nil {
		t.Fatal(err)
	}
	client := refreshFake{
		entries: []aws.ParameterMetadata{{Name: "/one", Version: 2}},
		result:  aws.DescribeResult{Complete: true},
	}
	if err := m.Refresh(context.Background(), client, "us-east-1", 1, nil); err != nil {
		t.Fatal(err)
	}
	if entry, ok := m.Get("/one"); !ok || entry.Version != 2 {
		t.Fatalf("refresh was overwritten by a stale mutation: %#v", entry)
	}
	if _, ok := m.Get("/gone"); ok {
		t.Fatal("a stale mutation restored a deleted parameter")
	}
}

func TestUpdateManyMergesAndPersists(t *testing.T) {
	m := newTestManager(t)
	if err := m.UpdateMany([]CacheEntry{{Name: "/keep", Version: 1}, {Name: "/change", Version: 1}}); err != nil {
		t.Fatal(err)
	}
	tags := map[string]string{"env": "test"}
	if err := m.UpdateMany([]CacheEntry{
		{Name: "/change", Version: 2, Tags: tags},
		{Name: "/add", Version: 1},
		{Name: "/add", Version: 3},
	}); err != nil {
		t.Fatal(err)
	}
	tags["env"] = "mutated by the caller"

	reloaded := &Manager{cachePath: m.cachePath, data: &CacheData{}}
	if err := reloaded.load(); err != nil {
		t.Fatal(err)
	}
	for _, manager := range []*Manager{m, reloaded} {
		if got := len(manager.GetAll()); got != 3 {
			t.Errorf("got %d entries, want 3", got)
		}
		for name, want := range map[string]int64{"/keep": 1, "/change": 2, "/add": 3} {
			if entry, ok := manager.Get(name); !ok || entry.Version != want {
				t.Errorf("%s: got %#v, want version %d", name, entry, want)
			}
		}
		if entry, _ := manager.Get("/change"); entry == nil || entry.Tags["env"] != "test" {
			t.Errorf("tags were not stored independently: %#v", entry)
		}
	}
}

func TestUpdateManyWithoutEntriesDoesNotWrite(t *testing.T) {
	m := newTestManager(t)
	if err := m.UpdateMany(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.cachePath); !os.IsNotExist(err) {
		t.Fatalf("expected no cache file, stat returned %v", err)
	}
}

func TestRepeatedRefreshInOneManagerPicksUpNewVersions(t *testing.T) {
	m := newTestManager(t)
	for version := int64(1); version <= 2; version++ {
		client := refreshFake{
			entries: []aws.ParameterMetadata{{Name: "/one", Version: version}},
			result:  aws.DescribeResult{Complete: true},
			tags:    map[string]string{},
		}
		if err := m.Refresh(context.Background(), client, "us-east-1", 1, nil); err != nil {
			t.Fatal(err)
		}
		if entry, ok := m.Get("/one"); !ok || entry.Version != version {
			t.Fatalf("got %#v, want version %d", entry, version)
		}
	}
}
