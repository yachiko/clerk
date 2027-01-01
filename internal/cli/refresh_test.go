package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/fatih/color"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/yachiko/clerk/internal/cache"
)

// captureStdout returns everything fn writes to os.Stdout, directly or in color.
func captureStdout(fn func()) string {
	GinkgoHelper()
	path := filepath.Join(GinkgoT().TempDir(), "stdout")
	f, err := os.Create(path)
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = f.Close() }()

	originalStdout, originalColor := os.Stdout, color.Output
	os.Stdout, color.Output = f, f
	defer func() { os.Stdout, color.Output = originalStdout, originalColor }()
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
				Expect(outputRefreshResult(cache.CacheStats{}, cache.CacheStats{LastRefresh: lastRefresh, Complete: true}, time.Second, ttl, false)).To(Succeed())
			})
			Expect(out).To(ContainSubstring(want))
		},
		Entry("short TTL", 10*time.Minute, "Cache valid until: 2026-01-02T10:10:00Z\n"),
		Entry("default TTL", 3*time.Hour, "Cache valid until: 2026-01-02T13:00:00Z\n"),
		Entry("TTL of zero", time.Duration(0), "Cache valid until: already expired (cache_ttl is 0)\n"),
	)

	It("does not report a truncated inventory as valid", func() {
		stats := cache.CacheStats{TotalEntries: 42, LastRefresh: lastRefresh}
		out := captureStdout(func() {
			Expect(outputRefreshResult(cache.CacheStats{}, stats, time.Second, time.Hour, false)).To(Succeed())
		})
		Expect(out).To(ContainSubstring("Cache valid until: already expired (incomplete; it will be refreshed again)\n"))
		Expect(out).To(ContainSubstring("describe_max_items"))
		Expect(out).NotTo(ContainSubstring("successfully"))

		previous := globalOpts.Output
		DeferCleanup(func() { globalOpts.Output = previous })
		globalOpts.Output = "json"
		out = captureStdout(func() {
			Expect(outputRefreshResult(cache.CacheStats{}, stats, time.Second, time.Hour, false)).To(Succeed())
		})
		Expect(out).To(ContainSubstring(`"inventory_incomplete": true`))
	})

	Describe("when tags are incomplete", func() {
		output := func(format string, tagsIncomplete bool) string {
			GinkgoHelper()
			previous := globalOpts.Output
			DeferCleanup(func() { globalOpts.Output = previous })
			globalOpts.Output = format
			return captureStdout(func() {
				stats := cache.CacheStats{TotalEntries: 42, LastRefresh: lastRefresh, Complete: true}
				Expect(outputRefreshResult(cache.CacheStats{}, stats, time.Second, time.Hour, tagsIncomplete)).To(Succeed())
			})
		}

		It("reports the saved inventory without claiming success", func() {
			out := output("plain", true)
			Expect(out).To(ContainSubstring("inventory saved, but tags are incomplete"))
			Expect(out).To(ContainSubstring("Total parameters: 42"))
			Expect(out).NotTo(ContainSubstring("successfully"))
		})

		It("marks only a partial result in JSON", func() {
			Expect(output("json", true)).To(And(ContainSubstring(`"tags_incomplete": true`), ContainSubstring(`"total_parameters": 42`)))
			Expect(output("json", false)).NotTo(ContainSubstring("incomplete"))
		})
	})
})

var _ = Describe("reportRefresh", func() {
	current := cache.CacheStats{TotalEntries: 42, Complete: true}

	report := func(refreshErr error) (out string, err error) {
		out = captureStdout(func() { err = reportRefresh(refreshErr, cache.CacheStats{}, current, time.Second, time.Hour) })
		return out, err
	}

	It("prints the result and still fails when tags are incomplete", func() {
		out, err := report(fmt.Errorf("%w (fetched 1 of 42)", cache.ErrTagsIncomplete))
		Expect(out).To(ContainSubstring("Total parameters: 42"))
		Expect(err).To(MatchError(cache.ErrTagsIncomplete))
		Expect(err).To(MatchError(ContainSubstring("fetched 1 of 42")))
	})

	It("prints no result when the inventory was not saved", func() {
		out, err := report(errors.New("denied"))
		Expect(out).To(BeEmpty())
		Expect(err).To(MatchError("failed to refresh cache: denied"))
	})

	It("succeeds when everything was fetched", func() {
		_, err := report(nil)
		Expect(err).NotTo(HaveOccurred())
	})
})
