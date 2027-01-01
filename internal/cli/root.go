package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

// GlobalOptions holds flags shared across all commands
type GlobalOptions struct {
	Region  string
	Profile string
	Output  string // "plain" or "json"
	Verbose bool
	Backend string
}

var globalOpts GlobalOptions
var rootCmd *cobra.Command

// NewRootCommand creates and returns the root command
func NewRootCommand(version, commit, buildTime string) *cobra.Command {
	rootCmd = &cobra.Command{
		Use:           "clerk",
		Short:         "Manage AWS Systems Manager Parameter Store with ease",
		Long:          `clerk - A CLI tool for managing AWS Systems Manager Parameter Store secrets and configurations`,
		SilenceErrors: true,
		SilenceUsage:  true,
	}

	// Add version command
	rootCmd.AddCommand(newVersionCommand(version, commit, buildTime))

	// Add global flags
	// Note: region default is empty to allow environment and config file to apply
	rootCmd.PersistentFlags().StringVar(&globalOpts.Region, "region", "", "AWS region (defaults to AWS_REGION, then the config file region)")
	rootCmd.PersistentFlags().StringVar(&globalOpts.Profile, "profile", "", "AWS profile to use (defaults to AWS_PROFILE, then the config file profile)")
	rootCmd.PersistentFlags().StringVar(&globalOpts.Output, "output", "plain", "Output format (plain or json)")
	rootCmd.PersistentFlags().BoolVar(&globalOpts.Verbose, "verbose", false, "Print the resolved AWS identity to stderr")
	rootCmd.PersistentFlags().StringVar(&globalOpts.Backend, "backend", "ssm", "Secret backend (ssm or secretsmanager)")

	// Initialize config commands
	InitConfigCommands(rootCmd)

	// Initialize data commands
	InitDataCommands(rootCmd)

	return rootCmd
}

// newVersionCommand creates the version subcommand
func newVersionCommand(version, commit, buildTime string) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Show version information",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Printf("clerk version %s\n", version)
			fmt.Printf("commit: %s\n", commit)
			fmt.Printf("built: %s\n", buildTime)
		},
	}
}

// Exit terminates the program with the given exit code and optional message
func Exit(code int, msg string) {
	if msg != "" {
		fmt.Fprintf(os.Stderr, "%s\n", msg)
	}
	os.Exit(code)
}
