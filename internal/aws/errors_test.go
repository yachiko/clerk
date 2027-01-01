package aws

import (
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/ssm/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("IsParameterNotFoundError", func() {
	DescribeTable("classifies errors",
		func(err error, want bool) {
			Expect(IsParameterNotFoundError(err)).To(Equal(want))
		},
		Entry("nil → false", nil, false),
		Entry("generic error → false", errors.New("boom"), false),
		Entry("typed ParameterNotFound → true", &types.ParameterNotFound{}, true),
		Entry("wrapped ParameterNotFound → true", fmt.Errorf("get failed: %w", &types.ParameterNotFound{}), true),
	)
})
