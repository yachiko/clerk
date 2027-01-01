package aws

import (
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

// publicNamespace holds parameters published by AWS. DescribeParameters leaves
// them out of an unfiltered listing but returns them for a matching name filter.
const publicNamespace = "aws/service"

// maxFilterValue is the longest filter value the API accepts.
const maxFilterValue = 1024

// filterableName matches the characters allowed in a parameter name. The
// service may reject a filter with any other value instead of matching nothing.
var filterableName = regexp.MustCompile(`^[a-zA-Z0-9_./-]+$`)

// nameFilters derives the server-side filter for a parammatch pattern. It may
// select more names than the pattern but never fewer, so callers must still
// apply parammatch.Match. It returns nil when no filter is safe or useful.
func nameFilters(pattern string) []types.ParameterStringFilter {
	value, _, wildcard := strings.Cut(pattern, "*")
	option := "Equals"
	if wildcard {
		option = "BeginsWith"
		// "/dev/*" also matches the hierarchy node "/dev" itself.
		if pattern == value+"*" {
			value = strings.TrimSuffix(value, "/")
		}
	}
	if value == "/" || len(value) > maxFilterValue || !filterableName.MatchString(value) {
		return nil
	}
	name := strings.TrimPrefix(value, "/")
	if strings.HasPrefix(name, publicNamespace) || strings.HasPrefix(publicNamespace, name) {
		return nil
	}
	return []types.ParameterStringFilter{{
		Key: aws.String("Name"), Option: aws.String(option), Values: []string{value},
	}}
}
