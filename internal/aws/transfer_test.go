package aws

import (
	"context"
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Transfer", func() {
	type stored struct{ paramType, tier, value string }

	var (
		fake   *fakeAWS
		params map[string]stored
		tags   map[string]map[string]string
		denied string // operation the endpoint refuses
		client *Client
	)

	addTags := func(name string, input map[string]any) {
		if tags[name] == nil {
			tags[name] = map[string]string{}
		}
		list, _ := input["Tags"].([]any)
		for _, item := range list {
			tag := item.(map[string]any)
			tags[name][tag["Key"].(string)] = tag["Value"].(string)
		}
	}

	BeforeEach(func() {
		params = map[string]stored{"/source": {"String", "Advanced", "new"}}
		tags = map[string]map[string]string{"/source": {"team": "core"}}
		denied = ""
		fake = &fakeAWS{respond: func(operation string, input map[string]any) (int, any) {
			if operation == denied {
				return http.StatusBadRequest, map[string]any{"__type": "AccessDeniedException"}
			}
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
				addTags(input["Name"].(string), input)
				return http.StatusOK, map[string]any{"Version": 2}
			case "AddTagsToResource":
				addTags(input["ResourceId"].(string), input)
				return http.StatusOK, map[string]any{}
			case "ListTagsForResource":
				list := []any{}
				for key, value := range tags[input["ResourceId"].(string)] {
					list = append(list, map[string]any{"Key": key, "Value": value})
				}
				return http.StatusOK, map[string]any{"TagList": list}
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

	It("returns the source's tags for a created destination", func() {
		result, err := transfer()
		Expect(err).NotTo(HaveOccurred())
		Expect(tags["/destination"]).To(Equal(map[string]string{"team": "core"}))
		Expect(result.Destination.Tags).To(Equal(tags["/destination"]))
	})

	It("returns known but empty tags when the source has none", func() {
		delete(tags, "/source")
		result, err := transfer()
		Expect(err).NotTo(HaveOccurred())
		Expect(result.Destination.Tags).To(And(Not(BeNil()), BeEmpty()))
	})

	Context("when overwriting a tagged destination", func() {
		BeforeEach(func() {
			params["/destination"] = stored{"String", "Advanced", "old"}
			tags["/destination"] = map[string]string{"team": "other", "env": "dev"}
		})

		It("returns the merged tags that are on the destination", func() {
			result, err := transfer()
			Expect(err).NotTo(HaveOccurred())
			Expect(result.Destination.Tags).To(Equal(map[string]string{"team": "core", "env": "dev"}))
		})

		It("reports no tags when they were not applied", func() {
			denied = "AddTagsToResource"
			result, err := transfer()
			Expect(err).To(MatchError(ContainSubstring("tags were not updated")))
			Expect(result.DestinationWritten).To(BeTrue())
			Expect(result.Destination).To(BeNil())
		})

		It("completes with unknown tags when they cannot be read back", func() {
			respond := fake.respond
			fake.respond = func(operation string, input map[string]any) (int, any) {
				if operation == "ListTagsForResource" && input["ResourceId"] == "/destination" {
					return http.StatusBadRequest, map[string]any{"__type": "AccessDeniedException"}
				}
				return respond(operation, input)
			}
			result, err := transfer()
			Expect(err).NotTo(HaveOccurred())
			Expect(result.Destination.Value).To(Equal("new"))
			Expect(result.Destination.Tags).To(BeNil())
		})
	})
})
