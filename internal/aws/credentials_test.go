package aws

import (
	"context"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/yachiko/clerk/internal/testutil/fakeaws"
)

var _ = Describe("Environment credentials with a saved profile", func() {
	const roleARN = "arn:aws:iam::123456789012:role/ci"

	var (
		fake *fakeaws.Server
		dir  string
	)

	// resolve loads the config for a profile and returns its access key and region.
	resolve := func(opts ClientOptions) (string, string) {
		cfg, err := LoadConfig(context.Background(), opts)
		Expect(err).NotTo(HaveOccurred())
		credentials, err := cfg.Credentials.Retrieve(context.Background())
		Expect(err).NotTo(HaveOccurred())
		return credentials.AccessKeyID, cfg.Region
	}
	saved := func(profile string) ClientOptions {
		return ClientOptions{Profile: profile, ProfileSet: true, PreferEnvCredentials: true}
	}

	BeforeEach(func() {
		fake = &fakeaws.Server{}
		fakeaws.Start(GinkgoT(), fake)
		dir = GinkgoT().TempDir()
		config := "[profile work]\nregion = ap-south-1\n" +
			"[profile bare]\nregion = ap-south-1\n" +
			"[profile mfa]\nregion = ap-south-1\nrole_arn = " + roleARN + "\nsource_profile = work\nmfa_serial = device\n"
		credentials := "[work]\naws_access_key_id = WORKKEY\naws_secret_access_key = worksecret\n"
		for key, content := range map[string]string{
			"AWS_CONFIG_FILE": config, "AWS_SHARED_CREDENTIALS_FILE": credentials, "TOKEN": "oidc-token",
		} {
			Expect(os.WriteFile(filepath.Join(dir, key), []byte(content), 0o600)).To(Succeed())
		}
		for key, value := range map[string]string{
			"HOME":                        dir,
			"AWS_CONFIG_FILE":             filepath.Join(dir, "AWS_CONFIG_FILE"),
			"AWS_SHARED_CREDENTIALS_FILE": filepath.Join(dir, "AWS_SHARED_CREDENTIALS_FILE"),
			"AWS_REGION":                  "",
			"AWS_ACCESS_KEY_ID":           "",
			"AWS_SECRET_ACCESS_KEY":       "",
			"AWS_SESSION_TOKEN":           "",
		} {
			GinkgoT().Setenv(key, value)
		}
	})

	// Not covered: web identity with AWS_PROFILE. The SDK resolves that case itself
	// and ignores AWS_ENDPOINT_URL while doing so, so a test would call real AWS.
	Context("from web identity", func() {
		BeforeEach(func() {
			GinkgoT().Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", filepath.Join(dir, "TOKEN"))
			GinkgoT().Setenv("AWS_ROLE_ARN", roleARN)
			GinkgoT().Setenv("AWS_ROLE_SESSION_NAME", "pipeline")
		})

		It("override the profile's credentials and keep its region", func() {
			key, region := resolve(saved("work"))
			Expect(key).To(Equal(fakeaws.WebIdentityAccessKeyID))
			Expect(region).To(Equal("ap-south-1"))
			Expect(fake.WebIdentity().Get("RoleArn")).To(Equal(roleARN))
			Expect(fake.WebIdentity().Get("RoleSessionName")).To(Equal("pipeline"))
			Expect(fake.WebIdentity().Get("WebIdentityToken")).To(Equal("oidc-token"))
		})

		It("do not need the profile's own credentials to be usable", func() {
			key, _ := resolve(saved("mfa"))
			Expect(key).To(Equal(fakeaws.WebIdentityAccessKeyID))
		})

		It("yield to static keys in the environment", func() {
			GinkgoT().Setenv("AWS_ACCESS_KEY_ID", "ENVKEY")
			GinkgoT().Setenv("AWS_SECRET_ACCESS_KEY", "envsecret")
			key, _ := resolve(saved("work"))
			Expect(key).To(Equal("ENVKEY"))
			Expect(fake.WebIdentity()).To(BeNil())
		})

		It("yield to an explicit --profile", func() {
			key, _ := resolve(ClientOptions{Profile: "work", ProfileSet: true})
			Expect(key).To(Equal("WORKKEY"))
			Expect(fake.WebIdentity()).To(BeNil())
		})

		It("fail clearly without a role", func() {
			GinkgoT().Setenv("AWS_ROLE_ARN", "")
			_, err := LoadConfig(context.Background(), saved("work"))
			Expect(err).To(MatchError(ContainSubstring("AWS_ROLE_ARN")))
		})
	})

	// The SDK treats container credentials as a fallback for a profile without
	// credentials, whichever way the profile is selected.
	DescribeTable("from a container endpoint are only a fallback",
		func(profile, expected string) {
			GinkgoT().Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI", os.Getenv("AWS_ENDPOINT_URL")+fakeaws.ContainerPath)
			key, _ := resolve(saved(profile))
			Expect(key).To(Equal(expected))

			GinkgoT().Setenv("AWS_PROFILE", profile)
			key, _ = resolve(ClientOptions{PreferEnvCredentials: true})
			Expect(key).To(Equal(expected))
		},
		Entry("profile with credentials", "work", "WORKKEY"),
		Entry("profile without credentials", "bare", fakeaws.ContainerAccessKeyID),
	)
})
