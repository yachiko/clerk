package cli

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/yachiko/clerk/internal/aws"
	"github.com/yachiko/clerk/internal/cache"
	"github.com/yachiko/clerk/internal/config"
	"github.com/yachiko/clerk/internal/testutil/fakeaws"
)

var _ = Describe("transferCacheEntry", func() {
	destination := func(tags map[string]string) *aws.Parameter {
		return &aws.Parameter{Name: "/dst", Type: "String", Version: 3, Value: "secret", LastModifiedDate: time.Unix(1700000000, 0), Tags: tags}
	}

	It("copies the metadata", func() {
		entry := transferCacheEntry(destination(nil))
		Expect(entry.Name).To(Equal("/dst"))
		Expect(entry.Type).To(Equal("String"))
		Expect(entry.Version).To(Equal(int64(3)))
		Expect(entry.LastModifiedDate).To(Equal(time.Unix(1700000000, 0)))
	})

	It("leaves unknown tags to be fetched", func() {
		entry := transferCacheEntry(destination(nil))
		Expect(entry.TagsComplete).To(BeFalse())
		Expect(entry.TagsFetchedAt.IsZero()).To(BeTrue())
	})

	DescribeTable("marks known tags as complete",
		func(tags map[string]string) {
			entry := transferCacheEntry(destination(tags))
			Expect(entry.Tags).To(Equal(tags))
			Expect(entry.TagsComplete).To(BeTrue())
			Expect(entry.TagsFetchedAt).To(BeTemporally("~", time.Now(), time.Minute))
		},
		Entry("none", map[string]string{}),
		Entry("some", map[string]string{"env": "dev"}),
	)
})

var _ = Describe("cp and mv", func() {
	// start serves one parameter, /src, that can be copied and deleted.
	start := func() *fakeaws.Server {
		GinkgoHelper()
		existing := map[any]bool{"/src": true}
		return fakeaws.Start(GinkgoT(), &fakeaws.Server{Respond: fakeaws.Handlers(map[string]func(map[string]any) any{
			"GetParameter": func(input map[string]any) any {
				if !existing[input["Name"]] {
					return nil
				}
				return map[string]any{"Parameter": map[string]any{"Name": input["Name"], "Type": "String", "Value": "v", "Version": 1}}
			},
			"DescribeParameters": func(map[string]any) any {
				return map[string]any{"Parameters": []any{map[string]any{"Name": "/src", "Type": "String", "Version": 1}}}
			},
			"ListTagsForResource": func(map[string]any) any { return map[string]any{"TagList": []any{}} },
			"PutParameter": func(input map[string]any) any {
				existing[input["Name"]] = true
				return map[string]any{"Version": 1}
			},
			"DeleteParameter": func(input map[string]any) any {
				delete(existing, input["Name"])
				return map[string]any{}
			},
		})})
	}

	// The last call must belong to the transfer itself: for cp the read that
	// verifies the write, for mv the deletion of the source.
	DescribeTable("cache the destination without reading it again",
		func(wantReads int, wantLast string, args ...string) {
			server := start()
			captureStdout(func() { Expect(runClerk(args...)).To(Succeed()) })

			manager, err := cache.NewManager(&config.Config{CacheTTL: time.Hour}, "us-east-1", "123456789012")
			Expect(err).NotTo(HaveOccurred())
			entries := manager.GetAll()
			Expect(entries).To(HaveLen(1))
			Expect(entries[0].Name).To(Equal("/dst"))

			operations := server.Operations()
			reads := 0
			for _, operation := range operations {
				if operation == "GetParameter" {
					reads++
				}
			}
			Expect(reads).To(Equal(wantReads))
			Expect(operations[len(operations)-1]).To(Equal(wantLast))
		},
		Entry("cp", 3, "GetParameter", "cp", "/src", "/dst"),
		Entry("mv", 4, "DeleteParameter", "mv", "/src", "/dst", "--force"),
	)

	It("gives up when mv cannot identify the account in time", func() {
		server := start()
		server.HangIdentity = true
		previous := moveTimeout
		DeferCleanup(func() { moveTimeout = previous })
		moveTimeout = 200 * time.Millisecond

		Expect(runClerk("mv", "/src", "/dst", "--force")).To(MatchError(ContainSubstring("deadline exceeded")))
		Expect(server.Operations()).To(BeEmpty())
	})
})
