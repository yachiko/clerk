package aws

import (
	"context"
	"net/http"
	"strings"

	awsSDK "github.com/aws/aws-sdk-go-v2/aws"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/yachiko/clerk/internal/testutil/fakeaws"
)

var _ = Describe("Server-side name filter", func() {
	DescribeTable("derives a filter from the pattern",
		func(pattern, option, value string) {
			filters := nameFilters(pattern)
			Expect(filters).To(HaveLen(1))
			Expect(awsSDK.ToString(filters[0].Key)).To(Equal("Name"))
			Expect(awsSDK.ToString(filters[0].Option)).To(Equal(option))
			Expect(filters[0].Values).To(Equal([]string{value}))
		},
		Entry("exact name", "/dev/db", "Equals", "/dev/db"),
		Entry("exact name without a slash", "token", "Equals", "token"),
		Entry("hierarchy keeps its own node", "/dev/*", "BeginsWith", "/dev"),
		Entry("relative hierarchy keeps its own node", "dev/*", "BeginsWith", "dev"),
		Entry("partial segment", "/dev/db-*", "BeginsWith", "/dev/db-"),
		Entry("inner wildcard", "/dev/*/password", "BeginsWith", "/dev/"),
		Entry("several wildcards", "/dev/*/db/*", "BeginsWith", "/dev/"),
		Entry("name that only resembles the public namespace", "/awsome/*", "BeginsWith", "/awsome"),
	)

	DescribeTable("sends no filter",
		func(pattern string) { Expect(nameFilters(pattern)).To(BeNil()) },
		Entry("empty", ""),
		Entry("root", "/"),
		Entry("star", "*"),
		Entry("root star", "/*"),
		Entry("leading wildcard", "*password"),
		Entry("wildcard directly after the root", "/*/password"),
		Entry("unsupported glob syntax", "/dev/[ab]*"),
		Entry("characters not allowed in names", "/dev/my db"),
		Entry("value longer than the API accepts", "/"+strings.Repeat("a", 1024)),
		Entry("public namespace", "/aws/service/*"),
		Entry("prefix of the public namespace", "/aws/*"),
		Entry("short prefix of the public namespace", "/a*"),
	)

	It("sends the filter on every page and still matches locally", func() {
		fake := &fakeaws.Server{Respond: func(r fakeaws.Request) (int, any) {
			// The service may return an empty page together with a token.
			if r.Input["NextToken"] == nil {
				return http.StatusOK, map[string]any{"Parameters": []any{}, "NextToken": "page-2"}
			}
			return http.StatusOK, map[string]any{"Parameters": []any{
				map[string]any{"Name": "/dev"},
				map[string]any{"Name": "/dev/db"},
				map[string]any{"Name": "/development/db"},
			}}
		}}
		fakeaws.Start(GinkgoT(), fake)
		client, err := NewClient(context.Background(), ClientOptions{})
		Expect(err).NotTo(HaveOccurred())

		params, err := client.ListParameters(context.Background(), "/dev/*", true)
		Expect(err).NotTo(HaveOccurred())
		var names []string
		for _, p := range params {
			names = append(names, p.Name)
		}
		Expect(names).To(Equal([]string{"/dev", "/dev/db"}))

		Expect(fake.Requests()).To(HaveLen(2))
		for _, call := range fake.Requests() {
			Expect(call.Operation).To(Equal("DescribeParameters"))
			Expect(call.Input["ParameterFilters"]).To(Equal([]any{
				map[string]any{"Key": "Name", "Option": "BeginsWith", "Values": []any{"/dev"}},
			}))
		}
	})

	It("sends no filter when listing everything", func() {
		fake := &fakeaws.Server{Respond: func(fakeaws.Request) (int, any) {
			return http.StatusOK, map[string]any{"Parameters": []any{map[string]any{"Name": "/dev"}}}
		}}
		fakeaws.Start(GinkgoT(), fake)
		client, err := NewClient(context.Background(), ClientOptions{})
		Expect(err).NotTo(HaveOccurred())

		params, err := client.ListParameters(context.Background(), "", true)
		Expect(err).NotTo(HaveOccurred())
		Expect(params).To(HaveLen(1))
		Expect(fake.Requests()).To(HaveLen(1))
		Expect(fake.Requests()[0].Input).NotTo(HaveKey("ParameterFilters"))
	})
})
