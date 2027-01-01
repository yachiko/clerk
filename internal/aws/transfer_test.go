package aws

import (
	"context"
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Transfer overwrite guard", func() {
	type stored struct{ paramType, tier, value string }

	var (
		fake   *fakeAWS
		params map[string]stored
		client *Client
	)

	BeforeEach(func() {
		params = map[string]stored{"/source": {"String", "Advanced", "new"}}
		fake = &fakeAWS{respond: func(operation string, input map[string]any) (int, any) {
			switch operation {
			case "GetParameter":
				name := input["Name"].(string)
				p, ok := params[name]
				if !ok {
					return http.StatusBadRequest, map[string]any{"__type": "ParameterNotFound"}
				}
				// Like the service, GetParameter does not report the tier.
				return http.StatusOK, map[string]any{"Parameter": map[string]any{
					"Name": name, "Type": p.paramType, "Value": p.value, "Version": 1,
				}}
			case "DescribeParameters":
				filter := input["ParameterFilters"].([]any)[0].(map[string]any)
				name := filter["Values"].([]any)[0].(string)
				p := params[name]
				return http.StatusOK, map[string]any{"Parameters": []any{
					map[string]any{"Name": name, "Type": p.paramType, "Tier": p.tier},
				}}
			case "PutParameter":
				params[input["Name"].(string)] = stored{input["Type"].(string), input["Tier"].(string), input["Value"].(string)}
				return http.StatusOK, map[string]any{"Version": 2}
			default:
				return http.StatusOK, map[string]any{}
			}
		}}
		startFakeAWS(fake)
		var err error
		client, err = NewClient(context.Background(), ClientOptions{})
		Expect(err).NotTo(HaveOccurred())
	})

	transfer := func() (TransferResult, error) {
		return client.Transfer(context.Background(), TransferInput{Source: "/source", Destination: "/destination", Overwrite: true})
	}

	It("overwrites a destination with the same type and tier", func() {
		params["/destination"] = stored{"String", "Advanced", "old"}
		result, err := transfer()
		Expect(err).NotTo(HaveOccurred())
		Expect(result.DestinationWritten).To(BeTrue())
		Expect(params["/destination"].value).To(Equal("new"))
	})

	It("creates a missing destination", func() {
		result, err := transfer()
		Expect(err).NotTo(HaveOccurred())
		Expect(result.DestinationWritten).To(BeTrue())
		Expect(params["/destination"]).To(Equal(stored{"String", "Advanced", "new"}))
	})

	DescribeTable("refuses a different destination before any write", func(destination stored) {
		params["/destination"] = destination
		result, err := transfer()
		Expect(err).To(MatchError(ContainSubstring("destination type/tier differs from source")))
		Expect(result.DestinationWritten).To(BeFalse())
		for _, call := range fake.calls {
			Expect(call.operation).NotTo(Equal("PutParameter"))
		}
		Expect(params["/destination"]).To(Equal(destination))
	},
		Entry("tier", stored{"String", "Standard", "old"}),
		Entry("type", stored{"SecureString", "Advanced", "old"}),
	)
})
