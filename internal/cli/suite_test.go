package cli

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestCLI(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "CLI Suite")
}

// runClerk runs a command line in this process and returns its error. Flag
// values live in package variables; building new commands sets them back to
// their defaults for the specs that follow.
func runClerk(args ...string) error {
	defer NewRootCommand("test", "", "")
	root := NewRootCommand("test", "", "")
	root.SetArgs(args)
	return root.Execute()
}
