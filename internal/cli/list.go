package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"text/tabwriter"
	"time"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/yachiko/clerk/internal/aws"
	"github.com/yachiko/clerk/internal/cache"
	"github.com/yachiko/clerk/internal/config"
	"github.com/yachiko/clerk/internal/parammatch"
)

var (
	listSort     string
	listShowTags bool
)

// InitListCommand initializes the LIST command
func InitListCommand() *cobra.Command {
	listCmd := &cobra.Command{
		Use:   "list [path]",
		Short: "List secrets in AWS Parameter Store",
		Long: `List secrets stored in AWS Parameter Store.

If no path is provided, all parameters are listed.
Supports glob patterns for filtering.

Examples:
  # List all parameters
  clerk list

  # List all parameters under /dev/
  clerk list "/dev/*"

  # List and sort by modification date
  clerk list --sort modified

  # List with tags
  clerk list "/dev/*" --tags

  # List as JSON
  clerk list --output json`,
		Args: cobra.MaximumNArgs(1),
		RunE: runList,
	}

	listCmd.Flags().StringVarP(&listSort, "sort", "s", "", "Sort by: name (n), created (c), modified (m)")
	listCmd.Flags().BoolVar(&listShowTags, "tags", false, "Show tags in output")

	return listCmd
}

func runList(cmd *cobra.Command, args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	path := "/*"
	if len(args) > 0 {
		path = args[0]
	}
	if _, err := parammatch.Match(path, ""); err != nil {
		return err
	}

	// Load config
	cfgMgr, err := config.NewManager()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	cfg := cfgMgr.Get()

	// Determine sort order
	sortBy := listSort
	if sortBy == "" {
		sortBy = cfg.DefaultSort
	}
	sortBy = normalizeSortOption(sortBy)

	// Create AWS client first (needed for cache manager)
	awsOpts, err := resolveAWSOptions(cmd, cfg)
	if err != nil {
		return err
	}

	client, err := aws.NewClient(ctx, awsOpts)
	if err != nil {
		return fmt.Errorf("failed to create AWS client: %w", err)
	}

	// Initialize cache with region and account ID
	cacheMgr, err := cache.NewManager(cfg, client.GetRegion(), client.GetAccountID(), client.GetBackend())
	if err != nil {
		return fmt.Errorf("failed to initialize cache: %w", err)
	}

	var entries []cache.CacheEntry

	// Check if cache is valid
	if !cacheMgr.IsExpired() {
		entries = cacheMgr.Search(path)
		if len(entries) > 0 {
			if listShowTags {
				refreshStaleTags(ctx, client, cacheMgr, entries, cfg.ParallelFetches)
			}
			entries = cacheMgr.Sort(entries, sortBy)
			return outputList(entries, sortBy, listShowTags)
		}
	}

	// Cache miss or expired - fetch from AWS
	params, err := client.ListParameters(ctx, path, true)
	if err != nil {
		return fmt.Errorf("failed to list parameters: %w", err)
	}

	// Convert to cache entries and filter
	entries = make([]cache.CacheEntry, 0, len(params))
	for _, p := range params {
		if matchPath(path, p.Name) {
			entry := cache.CacheEntry{
				Name:             p.Name,
				Type:             p.Type,
				Version:          p.Version,
				LastModifiedDate: p.LastModifiedDate,
				Tags:             p.Tags,
			}
			entries = append(entries, entry)
		}
	}
	if listShowTags {
		fetchStaleTags(ctx, client, entries, cfg.ParallelFetches)
	}

	// Sort
	entries = cacheMgr.Sort(entries, sortBy)

	return outputList(entries, sortBy, listShowTags)
}

// listTagTTL is how long cached tags are shown without being fetched again.
const listTagTTL = 15 * time.Minute

type tagGetter interface {
	GetParameterTags(ctx context.Context, name string) (map[string]string, error)
}

type tagCache interface {
	UpdateMany(entries []cache.CacheEntry) error
}

// refreshStaleTags updates entries in place with current tags and stores the
// results in one cache write.
func refreshStaleTags(ctx context.Context, client tagGetter, store tagCache, entries []cache.CacheEntry, parallel int) {
	fetched := fetchStaleTags(ctx, client, entries, parallel)
	if len(fetched) == 0 {
		return
	}
	// A cache failure must not hide a successfully enriched list result.
	_ = store.UpdateMany(fetched)
}

// fetchStaleTags fetches tags for every entry without fresh ones, running at
// most parallel requests at a time, and updates entries in place. It returns
// the entries worth caching: those whose fetch was cut short by ctx only carry
// the error for display.
func fetchStaleTags(ctx context.Context, client tagGetter, entries []cache.CacheEntry, parallel int) []cache.CacheEntry {
	var stale []int
	for i := range entries {
		if !entries[i].TagsComplete || entries[i].TagsFetchedAt.IsZero() || time.Since(entries[i].TagsFetchedAt) >= listTagTTL {
			stale = append(stale, i)
		}
	}

	cacheable := make([]bool, len(stale))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(max(parallel, 1), len(stale)) {
		wg.Go(func() {
			for {
				n := int(next.Add(1)) - 1
				if n >= len(stale) {
					return
				}
				cacheable[n] = fetchEntryTags(ctx, client, &entries[stale[n]])
			}
		})
	}
	wg.Wait()

	var fetched []cache.CacheEntry
	for n, i := range stale {
		if cacheable[n] {
			fetched = append(fetched, entries[i])
		}
	}
	return fetched
}

// fetchEntryTags updates one entry and reports whether the outcome says
// something about the parameter, rather than about ctx ending.
func fetchEntryTags(ctx context.Context, client tagGetter, entry *cache.CacheEntry) bool {
	err := ctx.Err()
	if err == nil {
		var tags map[string]string
		tags, err = client.GetParameterTags(ctx, entry.Name)
		if err == nil {
			entry.Tags = tags
			entry.TagsFetchedAt = time.Now()
			entry.TagsComplete = true
			entry.TagsError = ""
			return true
		}
	}
	entry.TagsError = err.Error()
	entry.TagsComplete = false
	return ctx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded)
}

// extractBasePath extracts the base path for API call
func extractBasePath(pattern string) string {
	if idx := strings.Index(pattern, "*"); idx > 0 {
		basePath := pattern[:idx]
		basePath = strings.TrimSuffix(basePath, "/")
		if basePath == "" {
			return "/"
		}
		return basePath
	}
	return pattern
}

// matchPath checks if a name matches the path pattern
func matchPath(pattern, name string) bool {
	ok, err := parammatch.Match(pattern, name)
	return err == nil && ok
}

// normalizeSortOption normalizes sort option aliases
func normalizeSortOption(sort string) string {
	switch strings.ToLower(sort) {
	case "n", "name":
		return "name"
	case "c", "created":
		return "created"
	case "m", "modified":
		return "modified"
	default:
		return "name"
	}
}

// outputList outputs the parameter list
func outputList(entries []cache.CacheEntry, sortBy string, showTagsArg ...bool) error {
	showTags := len(showTagsArg) > 0 && showTagsArg[0]
	if globalOpts.Output == "json" {
		if !showTags {
			entries = append([]cache.CacheEntry(nil), entries...)
			for i := range entries {
				entries[i].Tags = nil
				entries[i].TagsFetchedAt = time.Time{}
				entries[i].TagsComplete = false
				entries[i].TagsError = ""
			}
		}
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(entries)
	}

	// Plain output
	if len(entries) == 0 {
		color.Yellow("No parameters found")
		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	header := "NAME\tTYPE\tVERSION\tMODIFIED"
	if showTags {
		header += "\tTAGS"
	}
	_, _ = fmt.Fprintln(w, header)
	_, _ = fmt.Fprintln(w, strings.Repeat("-", 70))

	for _, entry := range entries {
		modified := entry.LastModifiedDate.Format("2006-01-02 15:04")
		if showTags {
			tags := formatListTags(entry)
			_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\n", entry.Name, entry.Type, entry.Version, modified, tags)
		} else {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%s\n", entry.Name, entry.Type, entry.Version, modified)
		}
	}

	_ = w.Flush()

	fmt.Fprintf(os.Stderr, "\nTotal: %d parameters\n", len(entries))
	return nil
}

func formatListTags(entry cache.CacheEntry) string {
	if entry.TagsError != "" {
		return "<unavailable: " + entry.TagsError + ">"
	}
	if !entry.TagsComplete {
		return "<unavailable>"
	}
	if len(entry.Tags) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(entry.Tags))
	for key, value := range entry.Tags {
		parts = append(parts, key+"="+value)
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}
