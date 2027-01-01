package cli

import (
	"os"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/yachiko/clerk/internal/testutil/fakeaws"
)

var _ = Describe("delete", func() {
	var server *fakeaws.Server

	// answer makes stdin look like a terminal at which text is typed after delay.
	answer := func(text string, delay time.Duration) {
		GinkgoHelper()
		r, w, err := os.Pipe()
		Expect(err).NotTo(HaveOccurred())
		previousStdin, previousTerminal := os.Stdin, stdinIsTerminal
		DeferCleanup(func() {
			os.Stdin, stdinIsTerminal = previousStdin, previousTerminal
			_ = r.Close()
		})
		os.Stdin, stdinIsTerminal = r, func() bool { return true }
		go func() {
			time.Sleep(delay)
			_, _ = w.WriteString(text)
			_ = w.Close()
		}()
	}

	BeforeEach(func() {
		server = fakeaws.Start(GinkgoT(), &fakeaws.Server{Respond: fakeaws.Handlers(map[string]func(map[string]any) any{
			"GetParameter": func(input map[string]any) any {
				return map[string]any{"Parameter": map[string]any{"Name": input["Name"], "Type": "String", "Version": 1}}
			},
			"DeleteParameter": func(map[string]any) any { return map[string]any{} },
		})})
		previous := stdinIsTerminal
		DeferCleanup(func() { stdinIsTerminal = previous })
		stdinIsTerminal = func() bool { return false }
	})

	It("does not count a slow confirmation against the AWS deadline", func() {
		previous := deleteTimeout
		DeferCleanup(func() { deleteTimeout = previous })
		deleteTimeout = time.Second
		answer("delete me\n", deleteTimeout+300*time.Millisecond)

		captureStdout(func() { Expect(runClerk("delete", "/p")).To(Succeed()) })
		Expect(server.Operations()).To(Equal([]string{"GetParameter", "DeleteParameter"}))
	})

	It("deletes nothing when the confirmation differs", func() {
		answer("yes\n", 0)
		captureStdout(func() { Expect(runClerk("delete", "/p")).To(Succeed()) })
		Expect(server.Operations()).To(Equal([]string{"GetParameter"}))
	})

	It("requires --force without a terminal", func() {
		Expect(runClerk("delete", "/p")).To(MatchError(ContainSubstring("--force")))
		Expect(server.Operations()).To(BeEmpty())
	})

	It("requires --force with JSON output, even at a terminal", func() {
		answer("delete me\n", 0)
		Expect(runClerk("delete", "/p", "--output", "json")).To(MatchError(ContainSubstring("--force")))
		Expect(server.Operations()).To(BeEmpty())
	})

	It("does not ask with --force", func() {
		out := captureStdout(func() { Expect(runClerk("delete", "/p", "--force", "--output", "json")).To(Succeed()) })
		Expect(out).To(MatchJSON(`{"name": "/p", "deleted": true, "message": "Parameter '/p' has been deleted"}`))
		Expect(server.Operations()).To(Equal([]string{"GetParameter", "DeleteParameter"}))
	})
})
