package aws

import (
	"bytes"
	"context"
	"sync"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/yachiko/clerk/internal/testutil/fakeaws"
)

var _ = Describe("AWS identity", func() {
	var fake *fakeaws.Server

	BeforeEach(func() {
		fake = &fakeaws.Server{Region: "eu-central-1"}
		fakeaws.Start(GinkgoT(), fake)
	})

	It("rejects an unsupported backend without contacting AWS", func() {
		// Without a region, loading the SDK config would fail first.
		GinkgoT().Setenv("AWS_REGION", "")
		_, err := NewClient(context.Background(), ClientOptions{Backend: "smm"})
		Expect(err).To(MatchError(`unsupported backend "smm" (valid: ssm, secretsmanager)`))
		Expect(fake.IdentityCalls()).To(BeZero())
		Expect(fake.Requests()).To(BeEmpty())
	})

	It("keeps the caller ARN on the client", func() {
		client, err := NewClient(context.Background(), ClientOptions{})
		Expect(err).NotTo(HaveOccurred())
		Expect(client.GetAccountID()).To(Equal("123456789012"))
		Expect(client.GetCallerARN()).To(Equal(fakeaws.CallerARN))
	})

	DescribeTable("writes one line without secrets", func(preferEnv bool) {
		var output bytes.Buffer
		_, err := NewClient(context.Background(), ClientOptions{IdentityOutput: &output, PreferEnvCredentials: preferEnv})
		Expect(err).NotTo(HaveOccurred())
		Expect(output.String()).To(Equal("AWS identity: account=123456789012 arn=" + fakeaws.CallerARN +
			" region=eu-central-1 backend=ssm credentials=EnvConfigCredentials\n"))
		for _, secret := range []string{"ENVKEY", "envsecret", "envtoken"} {
			Expect(output.String()).NotTo(ContainSubstring(secret))
		}
	},
		Entry("credentials resolved by the SDK", false),
		Entry("environment credentials passed explicitly", true),
	)

	It("looks the identity up once while creating the client by default", func() {
		client, err := NewClient(context.Background(), ClientOptions{})
		Expect(err).NotTo(HaveOccurred())
		Expect(fake.IdentityCalls()).To(Equal(1))
		Expect(client.GetAccountID()).To(Equal("123456789012"))
		Expect(fake.IdentityCalls()).To(Equal(1))
	})

	It("fails to create a client by default when the lookup fails", func() {
		fake.DenyIdentity = true
		_, err := NewClient(context.Background(), ClientOptions{})
		Expect(err).To(MatchError(ContainSubstring("failed to get AWS account ID")))
	})

	It("defers the lookup to the first use and makes it once", func() {
		client, err := NewClient(context.Background(), ClientOptions{DeferIdentity: true})
		Expect(err).NotTo(HaveOccurred())
		Expect(fake.IdentityCalls()).To(BeZero())

		var wg sync.WaitGroup
		for range 10 {
			wg.Go(func() {
				defer GinkgoRecover()
				Expect(client.GetAccountID()).To(Equal("123456789012"))
				Expect(client.GetCallerARN()).To(Equal(fakeaws.CallerARN))
			})
		}
		wg.Wait()
		Expect(fake.IdentityCalls()).To(Equal(1))
	})

	It("returns an empty identity when a deferred lookup fails, without retrying", func() {
		fake.DenyIdentity = true
		client, err := NewClient(context.Background(), ClientOptions{DeferIdentity: true})
		Expect(err).NotTo(HaveOccurred())
		Expect(client.GetAccountID()).To(BeEmpty())
		Expect(client.GetCallerARN()).To(BeEmpty())
		Expect(fake.IdentityCalls()).To(Equal(1))
	})

	It("does not defer the lookup when the identity is printed", func() {
		var output bytes.Buffer
		_, err := NewClient(context.Background(), ClientOptions{DeferIdentity: true, IdentityOutput: &output})
		Expect(err).NotTo(HaveOccurred())
		Expect(fake.IdentityCalls()).To(Equal(1))
		Expect(output.String()).To(ContainSubstring("account=123456789012"))
	})
})
