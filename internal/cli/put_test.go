package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing/iotest"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/yachiko/clerk/internal/aws"
)

var _ = Describe("decideExisting", func() {
	DescribeTable("requires consent only to replace an existing parameter",
		func(exists, overwrite, interactive, jsonOutput bool, want existingAction) {
			Expect(decideExisting(exists, overwrite, interactive, jsonOutput)).To(Equal(want))
		},
		Entry("new, interactive", false, false, true, false, existingProceed),
		Entry("new, non-interactive", false, false, false, false, existingProceed),
		Entry("new, JSON", false, false, true, true, existingProceed),
		Entry("new, --overwrite", false, true, false, false, existingProceed),
		Entry("existing, interactive", true, false, true, false, existingConfirm),
		Entry("existing, non-interactive", true, false, false, false, existingRefuse),
		Entry("existing, interactive with JSON", true, false, true, true, existingRefuse),
		Entry("existing, non-interactive with JSON", true, false, false, true, existingRefuse),
		Entry("existing, --overwrite, interactive", true, true, true, false, existingProceed),
		Entry("existing, --overwrite, non-interactive", true, true, false, false, existingProceed),
		Entry("existing, --overwrite, JSON", true, true, false, true, existingProceed),
	)
})

var _ = Describe("confirmReplace", func() {
	existing := &aws.Parameter{
		Type: "SecureString", Version: 7, Value: "ciphertext",
		LastModifiedDate: time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC),
	}

	DescribeTable("accepts only an explicit yes",
		func(answer string, want bool) {
			got, err := confirmReplace(strings.NewReader(answer), &bytes.Buffer{}, "/p", existing, "1", "r")
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal(want))
		},
		Entry("y", "y\n", true),
		Entry("YES with spaces", "  YES \r\n", true),
		Entry("y without a newline", "y", true),
		Entry("empty line", "\n", false),
		Entry("n", "n\n", false),
		Entry("something else", "yep\n", false),
	)

	It("shows what will be replaced, without the value", func() {
		var out bytes.Buffer
		_, err := confirmReplace(strings.NewReader("n\n"), &out, "/dev/key", existing, "123456789012", "eu-west-1")
		Expect(err).NotTo(HaveOccurred())
		for _, want := range []string{"/dev/key", "SecureString", "7", "2026-01-02T10:00:00Z", "123456789012", "eu-west-1", "[y/N]"} {
			Expect(out.String()).To(ContainSubstring(want))
		}
		Expect(out.String()).NotTo(ContainSubstring("ciphertext"))
	})

	It("fails when input ends without an answer", func() {
		ok, err := confirmReplace(strings.NewReader(""), &bytes.Buffer{}, "/p", existing, "1", "r")
		Expect(ok).To(BeFalse())
		Expect(err).To(MatchError(ContainSubstring("--overwrite")))
	})

	It("reports a read failure", func() {
		ok, err := confirmReplace(iotest.ErrReader(errors.New("broken")), &bytes.Buffer{}, "/p", existing, "1", "r")
		Expect(ok).To(BeFalse())
		Expect(err).To(MatchError(ContainSubstring("broken")))
	})
})
