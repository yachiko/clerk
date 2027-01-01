package cache

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/yachiko/clerk/internal/aws"
)

// tagHookClient lists entries and answers tag requests with onTags.
type tagHookClient struct {
	refreshFake
	onTags func(ctx context.Context, name string) (map[string]string, error)
}

func (c tagHookClient) GetParameterTags(ctx context.Context, name string) (map[string]string, error) {
	return c.onTags(ctx, name)
}

func completeInventory(names ...string) refreshFake {
	f := refreshFake{result: aws.DescribeResult{Complete: true}}
	for _, name := range names {
		f.entries = append(f.entries, aws.ParameterMetadata{Name: name, Type: "String", Version: 2})
	}
	return f
}

// reload returns a manager that reads m's cache file as another process would.
func reload(t *testing.T, m *Manager) *Manager {
	t.Helper()
	other := &Manager{
		cachePath: m.cachePath, lockFile: m.lockFile, ttl: m.ttl,
		data: &CacheData{Entries: []CacheEntry{}}, changes: map[string]*CacheEntry{},
	}
	if err := other.load(); err != nil {
		t.Fatal(err)
	}
	return other
}

func TestRefreshBoundsConcurrentTagFetches(t *testing.T) {
	const parallel = 3
	names := make([]string, 50)
	for i := range names {
		names[i] = fmt.Sprintf("/p%d", i)
	}
	var mu sync.Mutex
	calls, inFlight, peak := 0, 0, 0
	full := make(chan struct{})
	client := tagHookClient{completeInventory(names...), func(ctx context.Context, _ string) (map[string]string, error) {
		mu.Lock()
		calls++
		inFlight++
		peak = max(peak, inFlight)
		if calls == parallel {
			close(full)
		}
		mu.Unlock()
		defer func() {
			mu.Lock()
			inFlight--
			mu.Unlock()
		}()
		// The first calls wait for each other, which needs all workers.
		select {
		case <-full:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := newTestManager(t).Refresh(ctx, client, "us-east-1", parallel, nil); err != nil {
		t.Fatal(err)
	}
	if calls != len(names) || peak != parallel {
		t.Fatalf("got %d calls with at most %d at a time, want %d and %d", calls, peak, len(names), parallel)
	}
}

func TestRefreshSavesInventoryBeforeFetchingTags(t *testing.T) {
	m := newTestManager(t)
	client := tagHookClient{completeInventory("/one", "/two"), func(context.Context, string) (map[string]string, error) {
		if got := len(reload(t, m).GetAll()); got != 2 {
			t.Errorf("got %d entries on disk during the tag phase, want 2", got)
		}
		return map[string]string{"env": "test"}, nil
	}}
	if err := m.Refresh(context.Background(), client, "us-east-1", 1, nil); err != nil {
		t.Fatal(err)
	}
	for _, e := range reload(t, m).GetAll() {
		if !e.TagsComplete || e.Tags["env"] != "test" {
			t.Errorf("tags were not saved: %#v", e)
		}
	}
}

func TestRefreshKeepsInventoryAndFetchedTagsWhenInterrupted(t *testing.T) {
	m := newTestManager(t)
	longAgo := time.Now().Add(-time.Hour)
	if err := m.UpdateMany([]CacheEntry{
		{Name: "/known", Version: 1, Tags: map[string]string{"env": "old"}, TagsComplete: true, TagsFetchedAt: longAgo},
		{Name: "/gone", Version: 1},
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	var calls []string
	client := tagHookClient{completeInventory("/known", "/first", "/second"), func(ctx context.Context, name string) (map[string]string, error) {
		calls = append(calls, name)
		if name == "/first" {
			return map[string]string{"env": "new"}, nil
		}
		<-ctx.Done()
		return nil, fmt.Errorf("request failed: %w", ctx.Err())
	}}

	err := m.Refresh(ctx, client, "us-east-1", 1, nil)
	if !errors.Is(err, ErrTagsIncomplete) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got error %v", err)
	}
	// Never fetched tags go first, and nothing starts after the deadline.
	if want := "[/first /second]"; fmt.Sprint(calls) != want {
		t.Errorf("got tag calls %v, want %s", calls, want)
	}

	for _, manager := range []*Manager{m, reload(t, m)} {
		if got := len(manager.GetAll()); got != 3 {
			t.Errorf("got %d entries, want 3", got)
		}
		if manager.IsExpired() {
			t.Error("a complete inventory must count as fresh")
		}
		for name, want := range map[string]struct {
			env      string
			complete bool
		}{"/known": {"old", true}, "/first": {"new", true}, "/second": {"", false}} {
			e, ok := manager.Get(name)
			if !ok || e.Version != 2 || e.Tags["env"] != want.env || e.TagsComplete != want.complete || e.TagsError != "" {
				t.Errorf("unexpected entry for %s: %#v", name, e)
			}
		}
	}

	// The next refresh fetches what is missing and leaves fresh tags alone.
	calls = nil
	client.onTags = func(_ context.Context, name string) (map[string]string, error) {
		calls = append(calls, name)
		return map[string]string{"env": "new"}, nil
	}
	if err := m.Refresh(context.Background(), client, "us-east-1", 1, nil); err != nil {
		t.Fatal(err)
	}
	if want := "[/second /known]"; fmt.Sprint(calls) != want {
		t.Errorf("got tag calls %v, want %s", calls, want)
	}
}

func TestRefreshRecordsTagErrorsOfTheParameterItself(t *testing.T) {
	m := newTestManager(t)
	client := tagHookClient{completeInventory("/denied"), func(context.Context, string) (map[string]string, error) {
		return nil, errors.New("access denied")
	}}
	if err := m.Refresh(context.Background(), client, "us-east-1", 1, nil); err != nil {
		t.Fatal(err)
	}
	if e, ok := m.Get("/denied"); !ok || e.TagsError != "access denied" || e.TagsComplete {
		t.Fatalf("unexpected entry: %#v", e)
	}
}

func TestRefreshRebasesChangesInBothPhases(t *testing.T) {
	for _, external := range []bool{false, true} {
		t.Run(fmt.Sprintf("other process %t", external), func(t *testing.T) {
			m := newTestManager(t)
			if err := m.UpdateMany([]CacheEntry{
				{Name: "/updated-1", Version: 1}, {Name: "/deleted-1", Version: 1},
				{Name: "/updated-2", Version: 1}, {Name: "/deleted-2", Version: 1},
				{Name: "/plain", Version: 1}, {Name: "/gone", Version: 1},
			}); err != nil {
				t.Fatal(err)
			}
			writer := m
			if external {
				writer = reload(t, m)
			}
			mutate := func(phase string) {
				if err := writer.UpdateMany([]CacheEntry{
					{Name: "/updated-" + phase, Version: 9}, {Name: "/added-" + phase, Version: 9},
				}); err != nil {
					t.Error(err)
				}
				if err := writer.Delete("/deleted-" + phase); err != nil {
					t.Error(err)
				}
			}

			var once sync.Once
			client := gatedTagClient{
				gatedRefreshClient: gatedRefreshClient{
					refreshFake: completeInventory("/updated-1", "/deleted-1", "/updated-2", "/deleted-2", "/plain"),
					started:     make(chan struct{}), release: make(chan struct{}),
				},
				onTags: func() { once.Do(func() { mutate("2") }) },
			}
			done := make(chan error, 1)
			go func() { done <- m.Refresh(context.Background(), client, "us-east-1", 2, nil) }()
			<-client.started
			mutate("1")
			close(client.release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}

			for _, manager := range []*Manager{m, reload(t, m)} {
				got := map[string]int64{}
				for _, e := range manager.GetAll() {
					got[e.Name] = e.Version
				}
				want := map[string]int64{"/updated-1": 9, "/added-1": 9, "/updated-2": 9, "/added-2": 9, "/plain": 2}
				if fmt.Sprint(got) != fmt.Sprint(want) {
					t.Errorf("got %v, want %v", got, want)
				}
				if e, _ := manager.Get("/plain"); e == nil || !e.TagsComplete {
					t.Errorf("tags of an unchanged entry were lost: %#v", e)
				}
			}
		})
	}
}

// gatedTagClient also runs onTags before answering each tag request.
type gatedTagClient struct {
	gatedRefreshClient
	onTags func()
}

func (c gatedTagClient) GetParameterTags(context.Context, string) (map[string]string, error) {
	c.onTags()
	return map[string]string{"env": "test"}, nil
}
