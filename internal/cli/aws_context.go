package cli

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/yachiko/clerk/internal/aws"
	"github.com/yachiko/clerk/internal/config"
)

// resolveAWSOptions applies the single precedence order used by every data
// command: command-line flag, explicitly saved Clerk setting, then the SDK's
// environment/shared-config resolution. Credentials are the exception: static
// credentials in the environment (e.g. from an assume-role wrapper) beat those
// of a saved profile, which still supplies the region and other shared settings.
// An explicit --profile supplies everything, including credentials.
func resolveAWSOptions(cmd *cobra.Command, cfg *config.Config) (aws.ClientOptions, error) {
	if cfg == nil {
		return aws.ClientOptions{}, fmt.Errorf("configuration is required")
	}
	region := cfg.Region
	profile := cfg.Profile
	profileSet := profile != ""
	profileFlag := cmd.Root().PersistentFlags().Changed("profile")
	if cmd.Root().PersistentFlags().Changed("region") {
		region = globalOpts.Region
	}
	if profileFlag {
		profile, profileSet = globalOpts.Profile, true
	}
	return aws.ClientOptions{
		Region: region, Profile: profile, ProfileSet: profileSet,
		PreferEnvCredentials: !profileFlag,
		DescribePageSize:     cfg.DescribePageSize, DescribeMaxItems: cfg.DescribeMaxItems,
		Backend: globalOpts.Backend,
	}, nil
}

func requireWritableBackend() error {
	if globalOpts.Backend == "secretsmanager" {
		return fmt.Errorf("the secretsmanager backend is read-only; put, delete, cp, and mv are not supported")
	}
	return nil
}
