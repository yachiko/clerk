package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/yachiko/clerk/internal/aws"
	"github.com/yachiko/clerk/internal/cache"
	"github.com/yachiko/clerk/internal/config"
)

// InitRefreshCommand initializes the REFRESH command
func InitRefreshCommand() *cobra.Command {
	refreshCmd := &cobra.Command{
		Use:   "refresh",
		Short: "Refresh the local cache of parameter metadata",
		Long: `Refresh the local cache by fetching all parameter metadata from AWS Parameter Store.

This command fetches parameter names, types, versions, modification dates, and tags.
Secret values are NOT cached for security reasons.

The parameter list is saved first, then tags are fetched in parallel. If fetching
tags is interrupted, the list stays usable and the command exits with an error;
run it again to fetch the remaining tags.

Examples:
  # Refresh cache
  clerk refresh

  # Refresh with specific profile
  clerk refresh --profile production

  # Refresh with JSON output
  clerk refresh --output json`,
		RunE: runRefresh,
	}

	return refreshCmd
}

func runRefresh(cmd *cobra.Command, args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// Load config
	cfgMgr, err := config.NewManager()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	cfg := cfgMgr.Get()

	// Create AWS client
	awsOpts, err := resolveAWSOptions(cmd, cfg)
	if err != nil {
		return err
	}

	client, err := aws.NewClient(ctx, awsOpts)
	if err != nil {
		return fmt.Errorf("failed to create AWS client: %w", err)
	}

	// Initialize cache manager with region and account ID
	cacheMgr, err := cache.NewManager(cfg, client.GetRegion(), client.GetAccountID(), client.GetBackend())
	if err != nil {
		return fmt.Errorf("failed to initialize cache: %w", err)
	}

	// Get previous stats for comparison
	prevStats := cacheMgr.GetStats()

	startTime := time.Now()

	// Create progress callback (for plain output)
	var progressCb cache.RefreshProgressCallback

	if globalOpts.Output != "json" {
		color.Cyan("Loading parameters...")
		progressCb = func(current, total int) {
			if total == 0 {
				fmt.Printf("\rLoaded: %d", current)
				return
			}
			if current == 1 {
				fmt.Println()
			}
			fmt.Printf("\rTags loaded: %d of %d", current, total)
		}
	}

	// Perform refresh
	effectiveRegion := client.GetRegion()

	err = cacheMgr.Refresh(ctx, client, effectiveRegion, cfg.ParallelFetches, progressCb)

	if globalOpts.Output != "json" {
		fmt.Println() // New line after progress
	}

	return reportRefresh(err, prevStats, cacheMgr.GetStats(), time.Since(startTime), cfg.CacheTTL)
}

// reportRefresh prints the result of a refresh that stored an inventory. It
// returns an error unless the refresh was complete.
func reportRefresh(refreshErr error, prev, current cache.CacheStats, duration, ttl time.Duration) error {
	partial := errors.Is(refreshErr, cache.ErrTagsIncomplete)
	if refreshErr != nil && !partial {
		return fmt.Errorf("failed to refresh cache: %w", refreshErr)
	}
	if err := outputRefreshResult(prev, current, duration, ttl, partial); err != nil {
		return err
	}
	if partial {
		return fmt.Errorf("%w; run the command again to fetch the rest", refreshErr)
	}
	return nil
}

func outputRefreshResult(prev, current cache.CacheStats, duration, ttl time.Duration, tagsIncomplete bool) error {
	if globalOpts.Output == "json" {
		result := struct {
			TotalParameters int     `json:"total_parameters"`
			PreviousCount   int     `json:"previous_count"`
			Region          string  `json:"region"`
			LastRefresh     string  `json:"last_refresh"`
			DurationSeconds float64 `json:"duration_seconds"`
			Added           int     `json:"added,omitempty"`
			Removed         int     `json:"removed,omitempty"`
			TagsIncomplete  bool    `json:"tags_incomplete,omitempty"`
			// InventoryIncomplete means that describe_max_items cut the list short.
			InventoryIncomplete bool `json:"inventory_incomplete,omitempty"`
		}{
			TotalParameters: current.TotalEntries,
			PreviousCount:   prev.TotalEntries,
			Region:          current.Region,
			LastRefresh:     current.LastRefresh.Format(time.RFC3339),
			DurationSeconds: duration.Seconds(),
			TagsIncomplete:  tagsIncomplete,

			InventoryIncomplete: !current.Complete,
		}

		if current.TotalEntries > prev.TotalEntries {
			result.Added = current.TotalEntries - prev.TotalEntries
		} else if current.TotalEntries < prev.TotalEntries {
			result.Removed = prev.TotalEntries - current.TotalEntries
		}

		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(result)
	}

	// Plain output
	fmt.Println()
	if !current.Complete {
		color.Yellow("Parameter list cut off at the describe_max_items limit; the cache is incomplete")
	}
	if tagsIncomplete {
		color.Yellow("Parameter inventory saved, but tags are incomplete")
	}
	if current.Complete && !tagsIncomplete {
		color.Green("✓ Cache refreshed successfully")
	}
	fmt.Println()

	color.Cyan("Statistics:")
	fmt.Printf("  Total parameters: %d\n", current.TotalEntries)

	// Show change
	diff := current.TotalEntries - prev.TotalEntries
	if diff > 0 {
		color.Green("  Change: +%d new parameters\n", diff)
	} else if diff < 0 {
		color.Yellow("  Change: %d parameters removed\n", -diff)
	} else if prev.TotalEntries > 0 {
		fmt.Println("  Change: no change")
	}

	fmt.Printf("  Region: %s\n", current.Region)
	fmt.Printf("  Duration: %.2fs\n", duration.Seconds())
	validUntil := current.LastRefresh.Add(ttl).Format(time.RFC3339)
	if !current.Complete {
		validUntil = "already expired (incomplete; it will be refreshed again)"
	} else if ttl == 0 {
		validUntil = "already expired (cache_ttl is 0)"
	}
	fmt.Printf("  Cache valid until: %s\n", validUntil)

	return nil
}
