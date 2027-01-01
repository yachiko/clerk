package aws

import (
	"bytes"
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("AWS identity", func() {
	BeforeEach(func() {
		startFakeAWS(&fakeAWS{})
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
