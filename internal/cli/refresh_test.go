package cli

import (
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/yachiko/clerk/internal/cache"
)

// captureStdout returns everything fn writes to os.Stdout.
func captureStdout(fn func()) string {
	GinkgoHelper()
	path := filepath.Join(GinkgoT().TempDir(), "stdout")
	f, err := os.Create(path)
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = f.Close() }()

	original := os.Stdout
	os.Stdout = f
	defer func() { os.Stdout = original }()
	fn()

	out, err := os.ReadFile(path)
	Expect(err).NotTo(HaveOccurred())
	return string(out)
}

var _ = Describe("outputRefreshResult", func() {
	lastRefresh := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)

	DescribeTable("reports cache validity from the configured TTL",
		func(ttl time.Duration, want string) {
			out := captureStdout(func() {
				Expect(outputRefreshResult(cache.CacheStats{}, cache.CacheStats{LastRefresh: lastRefresh}, time.Second, ttl)).To(Succeed())
			})
			Expect(out).To(ContainSubstring(want))
		},
		Entry("short TTL", 10*time.Minute, "Cache valid until: 2026-01-02T10:10:00Z\n"),
		Entry("default TTL", 3*time.Hour, "Cache valid until: 2026-01-02T13:00:00Z\n"),
		Entry("TTL of zero", time.Duration(0), "Cache valid until: already expired (cache_ttl is 0)\n"),
	)
})
