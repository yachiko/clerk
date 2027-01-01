package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/cobra"
	"github.com/yachiko/clerk/internal/aws"
	"github.com/yachiko/clerk/internal/config"
)

// clearAWSEnv isolates a spec from the developer's AWS environment.
func clearAWSEnv() {
	for _, entry := range os.Environ() {
		if key, _, _ := strings.Cut(entry, "="); strings.HasPrefix(key, "AWS_") {
			GinkgoT().Setenv(key, "")
		}
	}
	GinkgoT().Setenv("AWS_EC2_METADATA_DISABLED", "true")
}

// writeSharedConfig points the SDK at shared files holding the given content.
// The SDK computes its default paths at init, so changing HOME is not enough.
func writeSharedConfig(configFile, credentialsFile string) {
	dir := GinkgoT().TempDir()
	GinkgoT().Setenv("HOME", dir)
	for key, content := range map[string]string{
		"AWS_CONFIG_FILE":             configFile,
		"AWS_SHARED_CREDENTIALS_FILE": credentialsFile,
	} {
		path := filepath.Join(dir, key)
		Expect(os.WriteFile(path, []byte(content), 0o600)).To(Succeed())
		GinkgoT().Setenv(key, path)
	}
}

var _ = Describe("AWS context resolution", func() {
	var root, cmd *cobra.Command

	BeforeEach(func() {
		globalOpts = GlobalOptions{}
		clearAWSEnv()
		root = &cobra.Command{Use: "clerk"}
		root.PersistentFlags().StringVar(&globalOpts.Region, "region", "", "")
		root.PersistentFlags().StringVar(&globalOpts.Profile, "profile", "", "")
		cmd = &cobra.Command{Use: "get"}
		root.AddCommand(cmd)
	})

	It("leaves an unspecified context for SDK environment and shared config", func() {
		opts, err := resolveAWSOptions(cmd, config.DefaultConfig())
		Expect(err).NotTo(HaveOccurred())
		Expect(opts.Region).To(BeEmpty())
		Expect(opts.ProfileSet).To(BeFalse())
	})

	It("gives explicit flags precedence and preserves explicit default profile", func() {
		Expect(root.PersistentFlags().Set("region", "eu-west-1")).To(Succeed())
		Expect(root.PersistentFlags().Set("profile", "default")).To(Succeed())
		opts, err := resolveAWSOptions(cmd, &config.Config{Region: "us-east-1", Profile: "production", DescribePageSize: 50})
		Expect(err).NotTo(HaveOccurred())
		Expect(opts.Region).To(Equal("eu-west-1"))
		Expect(opts.Profile).To(Equal("default"))
		Expect(opts.ProfileSet).To(BeTrue())
	})

	It("applies a saved profile when the environment has no static credentials", func() {
		opts, err := resolveAWSOptions(cmd, &config.Config{Profile: "default"})
		Expect(err).NotTo(HaveOccurred())
		Expect(opts.Profile).To(Equal("default"))
		Expect(opts.ProfileSet).To(BeTrue())
	})

	It("keeps a saved profile next to environment credentials", func() {
		GinkgoT().Setenv("AWS_ACCESS_KEY_ID", "AKIAEXAMPLE")
		GinkgoT().Setenv("AWS_SECRET_ACCESS_KEY", "secret")
		opts, err := resolveAWSOptions(cmd, &config.Config{Region: "us-west-2", Profile: "default"})
		Expect(err).NotTo(HaveOccurred())
		Expect(opts.Region).To(Equal("us-west-2"))
		Expect(opts.Profile).To(Equal("default"))
		Expect(opts.ProfileSet).To(BeTrue())
		Expect(opts.PreferEnvCredentials).To(BeTrue())
	})

	It("lets an explicit --profile override environment credentials", func() {
		GinkgoT().Setenv("AWS_ACCESS_KEY_ID", "AKIAEXAMPLE")
		GinkgoT().Setenv("AWS_SECRET_ACCESS_KEY", "secret")
		Expect(root.PersistentFlags().Set("profile", "production")).To(Succeed())
		opts, err := resolveAWSOptions(cmd, &config.Config{Profile: "default"})
		Expect(err).NotTo(HaveOccurred())
		Expect(opts.Profile).To(Equal("production"))
		Expect(opts.ProfileSet).To(BeTrue())
		Expect(opts.PreferEnvCredentials).To(BeFalse())
	})

	It("sends the AWS identity to stderr only with --verbose", func() {
		var stderr bytes.Buffer
		root.SetErr(&stderr)
		opts, err := resolveAWSOptions(cmd, config.DefaultConfig())
		Expect(err).NotTo(HaveOccurred())
		Expect(opts.IdentityOutput).To(BeNil())

		globalOpts.Verbose = true
		opts, err = resolveAWSOptions(cmd, config.DefaultConfig())
		Expect(err).NotTo(HaveOccurred())
		Expect(opts.IdentityOutput).To(BeIdenticalTo(&stderr))
	})

	DescribeTable("defers the identity lookup only where it is not needed",
		func(name string, verbose, deferred bool) {
			globalOpts.Verbose = verbose
			command := &cobra.Command{Use: name}
			root.AddCommand(command)
			opts, err := resolveAWSOptions(command, config.DefaultConfig())
			Expect(err).NotTo(HaveOccurred())
			Expect(opts.DeferIdentity).To(Equal(deferred))
		},
		Entry("get", "get <name>", false, true),
		Entry("get --verbose", "get <name>", true, false),
		Entry("list", "list", false, false),
		Entry("put", "put", false, false),
		Entry("delete", "delete", false, false),
		Entry("cp", "cp", false, false),
		Entry("mv", "mv", false, false),
		Entry("refresh", "refresh", false, false),
		Entry("browse", "browse", false, false),
	)

	DescribeTable("leaves region and profile to the SDK when the environment sets them",
		func(key string, regionFromSaved, profileFromSaved bool) {
			GinkgoT().Setenv(key, "from-env")
			opts, err := resolveAWSOptions(cmd, &config.Config{Region: "us-west-2", Profile: "work"})
			Expect(err).NotTo(HaveOccurred())
			Expect(opts.Region == "us-west-2").To(Equal(regionFromSaved))
			Expect(opts.ProfileSet).To(Equal(profileFromSaved))
		},
		Entry("AWS_REGION", "AWS_REGION", false, true),
		Entry("AWS_DEFAULT_REGION", "AWS_DEFAULT_REGION", false, true),
		Entry("AWS_PROFILE", "AWS_PROFILE", true, false),
		Entry("AWS_DEFAULT_PROFILE", "AWS_DEFAULT_PROFILE", true, false),
	)

	Describe("loaded SDK configuration", func() {
		const (
			defaultRegion = "[default]\nregion = us-east-1\n"
			workRegion    = "[profile work]\nregion = eu-central-1\n"
			otherRegion   = "[profile other]\nregion = ap-south-1\n"
			profileKeys   = "[work]\naws_access_key_id = WORKKEY\naws_secret_access_key = worksecret\n" +
				"[other]\naws_access_key_id = OTHERKEY\naws_secret_access_key = othersecret\n"
		)
		envCredentials := map[string]string{
			"AWS_ACCESS_KEY_ID": "ENVKEY", "AWS_SECRET_ACCESS_KEY": "envsecret", "AWS_SESSION_TOKEN": "envtoken",
		}

		type contextCase struct {
			sharedConfig string
			saved        config.Config
			flags        map[string]string
			env          []map[string]string
			key          string
			token        string
			region       string
		}

		DescribeTable("resolves credentials and region", func(tc contextCase) {
			writeSharedConfig(tc.sharedConfig, profileKeys)
			for _, vars := range tc.env {
				for key, value := range vars {
					GinkgoT().Setenv(key, value)
				}
			}
			for name, value := range tc.flags {
				Expect(root.PersistentFlags().Set(name, value)).To(Succeed())
			}

			opts, err := resolveAWSOptions(cmd, &tc.saved)
			Expect(err).NotTo(HaveOccurred())
			cfg, err := aws.LoadConfig(context.Background(), opts)
			Expect(err).NotTo(HaveOccurred())
			credentials, err := cfg.Credentials.Retrieve(context.Background())
			Expect(err).NotTo(HaveOccurred())

			Expect(credentials.AccessKeyID).To(Equal(tc.key))
			Expect(credentials.SessionToken).To(Equal(tc.token))
			Expect(cfg.Region).To(Equal(tc.region))
		},
			Entry("saved profile without environment credentials", contextCase{
				sharedConfig: defaultRegion + workRegion,
				saved:        config.Config{Profile: "work"},
				key:          "WORKKEY", region: "eu-central-1",
			}),
			Entry("saved profile with environment credentials", contextCase{
				sharedConfig: defaultRegion + workRegion,
				saved:        config.Config{Profile: "work"},
				env:          []map[string]string{envCredentials},
				key:          "ENVKEY", token: "envtoken", region: "eu-central-1",
			}),
			Entry("saved profile with legacy environment credentials", contextCase{
				sharedConfig: defaultRegion + workRegion,
				saved:        config.Config{Profile: "work"},
				env:          []map[string]string{{"AWS_ACCESS_KEY": "LEGACYKEY", "AWS_SECRET_KEY": "legacysecret"}},
				key:          "LEGACYKEY", region: "eu-central-1",
			}),
			Entry("saved profile with only part of a key pair in the environment", contextCase{
				sharedConfig: defaultRegion + workRegion,
				saved:        config.Config{Profile: "work"},
				env:          []map[string]string{{"AWS_ACCESS_KEY_ID": "ENVKEY"}},
				key:          "WORKKEY", region: "eu-central-1",
			}),
			Entry("saved profile as the only region source with environment credentials", contextCase{
				sharedConfig: workRegion,
				saved:        config.Config{Profile: "work"},
				env:          []map[string]string{envCredentials},
				key:          "ENVKEY", token: "envtoken", region: "eu-central-1",
			}),
			Entry("--profile with environment credentials", contextCase{
				sharedConfig: defaultRegion + workRegion + otherRegion,
				saved:        config.Config{Profile: "work"},
				flags:        map[string]string{"profile": "other"},
				env:          []map[string]string{envCredentials},
				key:          "OTHERKEY", region: "ap-south-1",
			}),
			Entry("AWS_PROFILE with environment credentials and no saved profile", contextCase{
				sharedConfig: defaultRegion + workRegion,
				env:          []map[string]string{envCredentials, {"AWS_PROFILE": "work"}},
				key:          "ENVKEY", token: "envtoken", region: "eu-central-1",
			}),
			Entry("--region over AWS_REGION and the saved region", contextCase{
				sharedConfig: workRegion,
				saved:        config.Config{Region: "us-west-2", Profile: "work"},
				flags:        map[string]string{"region": "eu-west-1"},
				env:          []map[string]string{{"AWS_REGION": "sa-east-1"}},
				key:          "WORKKEY", region: "eu-west-1",
			}),
			Entry("AWS_REGION over the saved region", contextCase{
				sharedConfig: workRegion,
				saved:        config.Config{Region: "us-west-2", Profile: "work"},
				env:          []map[string]string{{"AWS_REGION": "sa-east-1"}},
				key:          "WORKKEY", region: "sa-east-1",
			}),
			Entry("AWS_DEFAULT_REGION over the saved region", contextCase{
				sharedConfig: workRegion,
				saved:        config.Config{Region: "us-west-2", Profile: "work"},
				env:          []map[string]string{{"AWS_DEFAULT_REGION": "sa-east-1"}},
				key:          "WORKKEY", region: "sa-east-1",
			}),
			Entry("the saved region over the profile's region", contextCase{
				sharedConfig: workRegion,
				saved:        config.Config{Region: "us-west-2", Profile: "work"},
				key:          "WORKKEY", region: "us-west-2",
			}),
			Entry("--profile over AWS_PROFILE and the saved profile", contextCase{
				sharedConfig: defaultRegion + workRegion + otherRegion,
				saved:        config.Config{Profile: "work"},
				flags:        map[string]string{"profile": "other"},
				env:          []map[string]string{{"AWS_PROFILE": "work"}},
				key:          "OTHERKEY", region: "ap-south-1",
			}),
			Entry("AWS_PROFILE over the saved profile", contextCase{
				sharedConfig: workRegion + otherRegion,
				saved:        config.Config{Profile: "work"},
				env:          []map[string]string{{"AWS_PROFILE": "other"}},
				key:          "OTHERKEY", region: "ap-south-1",
			}),
			Entry("environment credentials with AWS_PROFILE over the saved profile", contextCase{
				sharedConfig: workRegion + otherRegion,
				saved:        config.Config{Profile: "work"},
				env:          []map[string]string{envCredentials, {"AWS_PROFILE": "other"}},
				key:          "ENVKEY", token: "envtoken", region: "ap-south-1",
			}),
		)
	})
})
