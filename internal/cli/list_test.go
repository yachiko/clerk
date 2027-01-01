package cli

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/yachiko/clerk/internal/cache"
)

// fakeTagGetter records the calls made to it and the peak number in flight.
type fakeTagGetter struct {
	mu             sync.Mutex
	calls          []string
	inFlight, peak int
	get            func(ctx context.Context, name string) (map[string]string, error)
}

func (f *fakeTagGetter) GetParameterTags(ctx context.Context, name string) (map[string]string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, name)
	f.inFlight++
	f.peak = max(f.peak, f.inFlight)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.inFlight--
		f.mu.Unlock()
	}()
	return f.get(ctx, name)
}

// fakeTagCache records each batch written to it.
type fakeTagCache struct {
	writes [][]cache.CacheEntry
	err    error
}

func (f *fakeTagCache) UpdateMany(entries []cache.CacheEntry) error {
	f.writes = append(f.writes, entries)
	return f.err
}

var _ = Describe("refreshStaleTags", func() {
	tagsFor := func(_ context.Context, name string) (map[string]string, error) {
		return map[string]string{"name": name}, nil
	}

	It("fetches only stale tags and writes the cache once", func() {
		now := time.Now()
		entries := []cache.CacheEntry{
			{Name: "/fresh", TagsComplete: true, TagsFetchedAt: now, Tags: map[string]string{"cached": "yes"}},
			{Name: "/old", TagsComplete: true, TagsFetchedAt: now.Add(-time.Hour)},
			{Name: "/failed", TagsFetchedAt: now, TagsError: "denied"},
			{Name: "/never"},
		}
		getter, store := &fakeTagGetter{get: tagsFor}, &fakeTagCache{}

		refreshStaleTags(context.Background(), getter, store, entries, 4)

		Expect(getter.calls).To(ConsistOf("/old", "/failed", "/never"))
		Expect(entries[0].Tags).To(Equal(map[string]string{"cached": "yes"}))
		for _, entry := range entries[1:] {
			Expect(entry.Tags).To(Equal(map[string]string{"name": entry.Name}))
			Expect(entry.TagsComplete).To(BeTrue())
			Expect(entry.TagsError).To(BeEmpty())
			Expect(entry.TagsFetchedAt).To(BeTemporally(">=", now))
		}
		Expect(store.writes).To(Equal([][]cache.CacheEntry{entries[1:]}))
	})

	It("runs fetches concurrently up to the limit", func() {
		const parallel = 3
		entries := make([]cache.CacheEntry, 12)
		for i := range entries {
			entries[i].Name = fmt.Sprintf("/p%d", i)
		}
		// The first fetches wait for each other, so a sequential
		// implementation runs into the timeout.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var mu sync.Mutex
		arrived, full := 0, make(chan struct{})
		getter := &fakeTagGetter{get: func(ctx context.Context, name string) (map[string]string, error) {
			mu.Lock()
			arrived++
			if arrived == parallel {
				close(full)
			}
			mu.Unlock()
			select {
			case <-full:
				return tagsFor(ctx, name)
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}}
		store := &fakeTagCache{}

		refreshStaleTags(ctx, getter, store, entries, parallel)

		Expect(ctx.Err()).NotTo(HaveOccurred())
		Expect(getter.calls).To(HaveLen(len(entries)))
		Expect(getter.peak).To(Equal(parallel))
		Expect(store.writes).To(HaveLen(1))
		Expect(store.writes[0]).To(HaveLen(len(entries)))
	})

	It("keeps the previous fetch time when a fetch fails", func() {
		fetchedAt := time.Now().Add(-time.Hour)
		entries := []cache.CacheEntry{{Name: "/denied", TagsComplete: true, TagsFetchedAt: fetchedAt}, {Name: "/new"}}
		getter := &fakeTagGetter{get: func(context.Context, string) (map[string]string, error) {
			return nil, errors.New("access denied")
		}}
		store := &fakeTagCache{}

		refreshStaleTags(context.Background(), getter, store, entries, 1)

		Expect(entries[0].TagsFetchedAt).To(Equal(fetchedAt))
		Expect(entries[1].TagsFetchedAt.IsZero()).To(BeTrue())
		for _, entry := range entries {
			Expect(entry.TagsComplete).To(BeFalse())
			Expect(formatListTags(entry)).To(Equal("<unavailable: access denied>"))
		}
		Expect(store.writes).To(Equal([][]cache.CacheEntry{entries}))
	})

	It("stops fetching once the context is done and caches only finished entries", func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		entries := []cache.CacheEntry{{Name: "/done"}, {Name: "/cut-short"}, {Name: "/not-started"}}
		getter := &fakeTagGetter{get: func(ctx context.Context, name string) (map[string]string, error) {
			if name == "/cut-short" {
				cancel()
				return nil, fmt.Errorf("request failed: %w", ctx.Err())
			}
			return tagsFor(ctx, name)
		}}
		store := &fakeTagCache{}

		refreshStaleTags(ctx, getter, store, entries, 1)

		Expect(getter.calls).To(Equal([]string{"/done", "/cut-short"}))
		Expect(store.writes).To(Equal([][]cache.CacheEntry{entries[:1]}))
		for _, entry := range entries[1:] {
			Expect(entry.TagsError).To(ContainSubstring("context canceled"))
			Expect(entry.TagsFetchedAt.IsZero()).To(BeTrue())
		}
	})

	It("keeps the fetched tags when the cache write fails", func() {
		entries := []cache.CacheEntry{{Name: "/p"}}
		refreshStaleTags(context.Background(), &fakeTagGetter{get: tagsFor}, &fakeTagCache{err: errors.New("disk full")}, entries, 1)
		Expect(entries[0].Tags).To(Equal(map[string]string{"name": "/p"}))
	})
})
