package aws

import (
	"context"
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/yachiko/clerk/internal/testutil/fakeaws"
)

var _ = Describe("GetParameterMetadata", func() {
	// metadataClient serves pages in order, chained by NextToken.
	metadataClient := func(pages ...[]any) (*Client, *fakeaws.Server) {
		next := 0
		fake := &fakeaws.Server{Respond: func(fakeaws.Request) (int, any) {
			output := map[string]any{"Parameters": pages[next]}
			next++
			if next < len(pages) {
				output["NextToken"] = "more"
			}
			return http.StatusOK, output
		}}
		fakeaws.Start(GinkgoT(), fake)
		client, err := NewClient(context.Background(), ClientOptions{})
		Expect(err).NotTo(HaveOccurred())
		return client, fake
	}
	parameter := map[string]any{"Name": "/dev/db", "Type": "String", "Tier": "Advanced"}

	It("finds a parameter after an empty page", func() {
		client, fake := metadataClient([]any{}, []any{parameter})
		metadata, err := client.GetParameterMetadata(context.Background(), "/dev/db")
		Expect(err).NotTo(HaveOccurred())
		Expect(metadata.Name).To(Equal("/dev/db"))
		Expect(metadata.Tier).To(Equal("Advanced"))
		Expect(fake.Requests()).To(HaveLen(2))
		Expect(fake.Requests()[1].Input).To(HaveKeyWithValue("NextToken", "more"))
	})

	It("stops paging once the parameter is found", func() {
		client, fake := metadataClient([]any{parameter}, []any{})
		_, err := client.GetParameterMetadata(context.Background(), "/dev/db")
		Expect(err).NotTo(HaveOccurred())
		Expect(fake.Requests()).To(HaveLen(1))
	})

	It("reports a missing parameter after the last page", func() {
		client, fake := metadataClient([]any{}, []any{map[string]any{"Name": "/dev/db2"}})
		_, err := client.GetParameterMetadata(context.Background(), "/dev/db")
		Expect(err).To(MatchError("parameter metadata not found: /dev/db"))
		Expect(fake.Requests()).To(HaveLen(2))
	})
})
