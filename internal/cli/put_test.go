package cli

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing/iotest"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/yachiko/clerk/internal/aws"
	"github.com/yachiko/clerk/internal/cache"
	"github.com/yachiko/clerk/internal/config"
	"github.com/yachiko/clerk/internal/testutil/fakeaws"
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

var _ = Describe("validatePutArgs", func() {
	DescribeTable("requires exactly one source for the value",
		func(args []string, file string, stdin, terminal bool, wantErrSub string) {
			previousFile, previousStdin, previousTerminal := putFile, putStdin, stdinIsTerminal
			DeferCleanup(func() { putFile, putStdin, stdinIsTerminal = previousFile, previousStdin, previousTerminal })
			putFile, putStdin = file, stdin
			stdinIsTerminal = func() bool { return terminal }

			err := validatePutArgs(nil, args)
			if wantErrSub == "" {
				Expect(err).NotTo(HaveOccurred())
				return
			}
			Expect(err).To(MatchError(ContainSubstring(wantErrSub)))
		},
		Entry("name only, at a terminal", []string{"/p"}, "", false, true, ""),
		Entry("name only, without a terminal", []string{"/p"}, "", false, false, "a literal value, --file, or --stdin is required"),
		Entry("literal value", []string{"/p", "v"}, "", false, false, ""),
		Entry("--file", []string{"/p"}, "f", false, false, ""),
		Entry("--stdin", []string{"/p"}, "", true, false, ""),
		Entry("--file with --stdin", []string{"/p"}, "f", true, true, "cannot be used together"),
		Entry("literal value with --stdin", []string{"/p", "v"}, "", true, true, "cannot be combined"),
		Entry("no name", []string{}, "", false, true, "accepts a name"),
	)
})

var _ = Describe("promptValue", func() {
	// answer makes the prompt return each line in turn, then io.EOF.
	answer := func(lines ...string) *[]string {
		previous := readHidden
		DeferCleanup(func() { readHidden = previous })
		prompts := &[]string{}
		readHidden = func(prompt string) (string, error) {
			*prompts = append(*prompts, prompt)
			if len(*prompts) > len(lines) {
				return "", io.EOF
			}
			return lines[len(*prompts)-1], nil
		}
		return prompts
	}

	It("returns a value entered twice, keeping whitespace", func() {
		prompts := answer(" s3cret ", " s3cret ")
		Expect(promptValue("/dev/key")).To(Equal(" s3cret "))
		Expect(*prompts).To(HaveLen(2))
		Expect((*prompts)[0]).To(ContainSubstring("/dev/key"))
	})

	DescribeTable("rejects unusable input",
		func(lines []string, wantErrSub string) {
			answer(lines...)
			value, err := promptValue("/dev/key")
			Expect(err).To(MatchError(ContainSubstring(wantErrSub)))
			Expect(value).To(BeEmpty())
			if len(lines) > 0 && lines[0] != "" {
				Expect(err.Error()).NotTo(ContainSubstring(lines[0]))
			}
		},
		Entry("different entries", []string{"s3cret", "s3cert"}, "do not match"),
		Entry("empty value", []string{""}, "cannot be empty"),
		Entry("possibly truncated value", []string{strings.Repeat("x", maxPromptBytes+1)}, "--file or --stdin"),
		Entry("no input", []string{}, "EOF"),
		Entry("input ending before the repeat", []string{"s3cret"}, "EOF"),
	)
})

var _ = Describe("put cache entry", func() {
	const account, region = "123456789012", "us-east-1"
	fetchedAt := time.Now().Add(-time.Hour).UTC()

	// run puts /p, which exists with version 1 unless exists is false, and
	// returns the cached entry afterwards.
	run := func(exists bool, cached *cache.CacheEntry, args ...string) *cache.CacheEntry {
		GinkgoHelper()
		fakeaws.Start(GinkgoT(), &fakeaws.Server{Respond: fakeaws.Handlers(map[string]func(map[string]any) any{
			"GetParameter": func(map[string]any) any {
				if !exists {
					return nil
				}
				return map[string]any{"Parameter": map[string]any{"Name": "/p", "Type": "String", "Version": 1}}
			},
			"PutParameter":      func(map[string]any) any { return map[string]any{"Version": 2} },
			"AddTagsToResource": func(map[string]any) any { return map[string]any{} },
		})})
		open := func() *cache.Manager {
			manager, err := cache.NewManager(&config.Config{CacheTTL: time.Hour}, region, account)
			Expect(err).NotTo(HaveOccurred())
			return manager
		}
		if cached != nil {
			Expect(open().Update(*cached)).To(Succeed())
		}
		captureStdout(func() {
			Expect(runClerk(append([]string{"put", "/p", "v", "--type", "String", "--overwrite"}, args...)...)).To(Succeed())
		})
		entry, ok := open().Get("/p")
		Expect(ok).To(BeTrue())
		Expect(entry.Version).To(Equal(int64(2)))
		return entry
	}
	known := func() *cache.CacheEntry {
		return &cache.CacheEntry{
			Name: "/p", Type: "String", Version: 1,
			Tags: map[string]string{"env": "dev", "team": "core"}, TagsComplete: true, TagsFetchedAt: fetchedAt,
			VersionHistory: []cache.VersionHistoryEntry{{Version: 1}},
		}
	}

	It("keeps known tags on an update without --tags", func() {
		entry := run(true, known())
		Expect(entry.Tags).To(Equal(map[string]string{"env": "dev", "team": "core"}))
		Expect(entry.TagsComplete).To(BeTrue())
		Expect(entry.TagsFetchedAt).To(BeTemporally("==", fetchedAt))
		Expect(entry.VersionHistory).To(HaveLen(1))
	})

	It("merges --tags into known tags on an update", func() {
		entry := run(true, known(), "--tags", "env=prod,owner=me")
		Expect(entry.Tags).To(Equal(map[string]string{"env": "prod", "team": "core", "owner": "me"}))
		Expect(entry.TagsFetchedAt).To(BeTemporally("==", fetchedAt))
	})

	It("leaves the tags of an uncached parameter to be fetched on an update", func() {
		entry := run(true, nil, "--tags", "owner=me")
		Expect(entry.Tags).To(Equal(map[string]string{"owner": "me"}))
		Expect(entry.TagsComplete).To(BeFalse())
	})

	It("caches exactly the tags sent on a create, ignoring a stale entry", func() {
		entry := run(false, known(), "--tags", "owner=me")
		Expect(entry.Tags).To(Equal(map[string]string{"owner": "me"}))
		Expect(entry.TagsComplete).To(BeTrue())
		Expect(entry.TagsFetchedAt).To(BeTemporally("~", time.Now(), time.Minute))
		Expect(entry.VersionHistory).To(BeEmpty())
	})
})
