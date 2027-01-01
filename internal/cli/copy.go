package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/yachiko/clerk/internal/aws"
	"github.com/yachiko/clerk/internal/cache"
	"github.com/yachiko/clerk/internal/config"
)

var copyOverwrite bool

// InitCopyCommand initializes the COPY command
func InitCopyCommand() *cobra.Command {
	copyCmd := &cobra.Command{
		Use:   "cp <source> <destination>",
		Short: "Copy a secret in AWS Parameter Store",
		Long: `Copy a secret from source to destination in AWS Parameter Store.

The destination inherits supported type, tags, and protection metadata. Existing
destinations are refused unless --overwrite is explicitly provided.

Examples:
  # Copy a secret
  clerk cp "/dev/database-password" "/dev/database-password-backup"

  # Copy with confirmation
  clerk cp "/prod/api-key" "/prod/api-key-backup"

  # Copy as JSON output
  clerk cp "/dev/secret" "/dev/secret-copy" --output json`,
		Args: cobra.ExactArgs(2),
		RunE: runCopy,
	}
	copyCmd.Flags().BoolVar(&copyOverwrite, "overwrite", false, "Replace an existing destination")

	return copyCmd
}

func runCopy(cmd *cobra.Command, args []string) error {
	if err := requireWritableBackend(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	source := args[0]
	destination := args[1]
	if err := validateParameterIdentifier(source, false); err != nil {
		return err
	}
	if err := validateParameterIdentifier(destination, false); err != nil {
		return err
	}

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

	transfer, err := client.Transfer(ctx, aws.TransferInput{Source: source, Destination: destination, Overwrite: copyOverwrite})
	if err != nil {
		return fmt.Errorf("failed to copy parameter: %w", err)
	}

	// Update cache with region and account ID
	cacheMgr, err := cache.NewManager(cfg, client.GetRegion(), client.GetAccountID(), client.GetBackend())

	// Cache update failures are non-fatal: the parameter already exists in AWS
	// and the next refresh will reconcile.
	if err == nil {
		_ = cacheMgr.Update(transferCacheEntry(transfer.Destination))
	}

	// Output result
	if globalOpts.Output == "json" {
		result := map[string]interface{}{
			"source":      source,
			"destination": destination,
			"type":        transfer.Source.Type,
			"account_id":  client.GetAccountID(),
			"region":      client.GetRegion(),
			"message":     "Parameter copied successfully",
		}
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(result)
	}

	fmt.Printf("✓ Parameter copied\n")
	fmt.Printf("  Source:      %s\n", source)
	fmt.Printf("  Destination: %s\n", destination)
	fmt.Printf("  Type:        %s\n", transfer.Source.Type)
	fmt.Printf("  Account:     %s\n", client.GetAccountID())
	fmt.Printf("  Region:      %s\n", client.GetRegion())

	return nil
}

// transferCacheEntry builds the cache entry for the verified destination of a
// transfer. Nil tags are unknown rather than absent, so they stay marked as
// incomplete and are fetched later.
func transferCacheEntry(destination *aws.Parameter) cache.CacheEntry {
	entry := cache.CacheEntry{
		Name:             destination.Name,
		Type:             destination.Type,
		Version:          destination.Version,
		LastModifiedDate: destination.LastModifiedDate,
	}
	if destination.Tags != nil {
		entry.Tags = destination.Tags
		entry.TagsComplete = true
		entry.TagsFetchedAt = time.Now()
	}
	return entry
}
