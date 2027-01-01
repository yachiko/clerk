package aws

import (
	"bytes"
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("AWS identity", func() {
	var fake *fakeAWS

	BeforeEach(func() {
		fake = &fakeAWS{}
		startFakeAWS(fake)
	})

	It("rejects an unsupported backend without contacting AWS", func() {
		// Without a region, loading the SDK config would fail first.
		GinkgoT().Setenv("AWS_REGION", "")
		_, err := NewClient(context.Background(), ClientOptions{Backend: "smm"})
		Expect(err).To(MatchError(`unsupported backend "smm" (valid: ssm, secretsmanager)`))
		Expect(fake.stsCalls).To(BeZero())
		Expect(fake.calls).To(BeEmpty())
	})

	It("keeps the caller ARN on the client", func() {
		client, err := NewClient(context.Background(), ClientOptions{})
		Expect(err).NotTo(HaveOccurred())
		Expect(client.GetAccountID()).To(Equal("123456789012"))
		Expect(client.GetCallerARN()).To(Equal(fakeCallerARN))
	})

	DescribeTable("writes one line without secrets", func(preferEnv bool) {
		var output bytes.Buffer
		_, err := NewClient(context.Background(), ClientOptions{IdentityOutput: &output, PreferEnvCredentials: preferEnv})
		Expect(err).NotTo(HaveOccurred())
		Expect(output.String()).To(Equal("AWS identity: account=123456789012 arn=" + fakeCallerARN +
			" region=eu-central-1 backend=ssm credentials=EnvConfigCredentials\n"))
		for _, secret := range []string{"ENVKEY", "envsecret", "envtoken"} {
			Expect(output.String()).NotTo(ContainSubstring(secret))
		}
	},
		Entry("credentials resolved by the SDK", false),
		Entry("environment credentials passed explicitly", true),
	)
})
