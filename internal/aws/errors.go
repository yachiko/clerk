package aws

import (
	"errors"

	"github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

// IsParameterNotFoundError checks if the error is a parameter not found error
func IsParameterNotFoundError(err error) bool {
	var pnf *types.ParameterNotFound
	return errors.As(err, &pnf)
}
