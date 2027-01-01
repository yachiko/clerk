package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"
	"github.com/yachiko/clerk/internal/aws"
	"github.com/yachiko/clerk/internal/config"
)

// resolveAWSOptions applies the single precedence order used by every data
// command to region and profile: command-line flag, environment, value saved in
// Clerk's config, then the SDK's shared-config defaults. Values found in the
// environment are left for the SDK to read. Static and web identity credentials
// in the environment (e.g. from an assume-role wrapper or a CI job) beat those of
// any profile except an explicit --profile; the profile still supplies the region
// and other shared settings.
func resolveAWSOptions(cmd *cobra.Command, cfg *config.Config) (aws.ClientOptions, error) {
	if cfg == nil {
		return aws.ClientOptions{}, fmt.Errorf("configuration is required")
	}
	var region, profile string
	if !anyEnv("AWS_REGION", "AWS_DEFAULT_REGION") {
		region = cfg.Region
	}
	if !anyEnv("AWS_PROFILE", "AWS_DEFAULT_PROFILE") {
		profile = cfg.Profile
	}
	profileSet := profile != ""
	profileFlag := cmd.Root().PersistentFlags().Changed("profile")
	if cmd.Root().PersistentFlags().Changed("region") {
		region = globalOpts.Region
	}
	if profileFlag {
		profile, profileSet = globalOpts.Profile, true
	}
	var identityOutput io.Writer
	if globalOpts.Verbose {
		identityOutput = cmd.ErrOrStderr()
	}
	return aws.ClientOptions{
		Region: region, Profile: profile, ProfileSet: profileSet,
		PreferEnvCredentials: !profileFlag,
		DescribePageSize:     cfg.DescribePageSize, DescribeMaxItems: cfg.DescribeMaxItems,
		Backend: globalOpts.Backend, IdentityOutput: identityOutput,
		DeferIdentity: !globalOpts.Verbose && skipsIdentity(cmd),
	}, nil
}

// skipsIdentity reports whether cmd runs without the account ID and caller ARN.
// Only list commands that never open the cache: its path contains the account ID.
func skipsIdentity(cmd *cobra.Command) bool {
	return cmd.Name() == "get" && cmd.Parent() == cmd.Root()
}

// anyEnv reports whether any of the variables has a non-empty value.
func anyEnv(keys ...string) bool {
	for _, key := range keys {
		if os.Getenv(key) != "" {
			return true
		}
	}
	return false
}

func requireWritableBackend() error {
	if globalOpts.Backend == "secretsmanager" {
		return fmt.Errorf("the secretsmanager backend is read-only; put, delete, cp, and mv are not supported")
	}
	return nil
}
