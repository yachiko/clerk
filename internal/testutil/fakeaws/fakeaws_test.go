package fakeaws

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

func loadConfig(t *testing.T) aws.Config {
	t.Helper()
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestServerRecordsAndAnswersRequests(t *testing.T) {
	s := Start(t, &Server{Region: "eu-west-1", Respond: Handlers(map[string]func(map[string]any) any{
		"GetParameter": func(input map[string]any) any {
			if input["Name"] != "/known" {
				return nil
			}
			return map[string]any{"Parameter": map[string]any{"Name": "/known", "Value": "v"}}
		},
	})})
	client := ssm.NewFromConfig(loadConfig(t))

	output, err := client.GetParameter(context.Background(), &ssm.GetParameterInput{Name: aws.String("/known")})
	if err != nil || aws.ToString(output.Parameter.Value) != "v" {
		t.Fatalf("got %v, %v", output, err)
	}
	_, err = client.GetParameter(context.Background(), &ssm.GetParameterInput{Name: aws.String("/missing")})
	if err == nil || !strings.Contains(err.Error(), "ParameterNotFound") {
		t.Fatalf("got error %v", err)
	}

	if got, want := s.Operations(), []string{"GetParameter", "GetParameter"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got operations %v, want %v", got, want)
	}
	first := s.Requests()[0]
	want := Request{
		Target: "AmazonSSM.GetParameter", Operation: "GetParameter", AccessKey: AccessKeyID, Region: "eu-west-1",
		Body: []byte(`{"Name":"/known"}`), Input: map[string]any{"Name": "/known"},
	}
	if !reflect.DeepEqual(first, want) {
		t.Errorf("got request %+v, want %+v", first, want)
	}
}

func TestServerIdentity(t *testing.T) {
	s := Start(t, &Server{AccountID: "111111111111"})
	client := sts.NewFromConfig(loadConfig(t))

	identity, err := client.GetCallerIdentity(context.Background(), &sts.GetCallerIdentityInput{})
	if err != nil || aws.ToString(identity.Account) != "111111111111" || aws.ToString(identity.Arn) != CallerARN {
		t.Fatalf("got %+v, %v", identity, err)
	}
	s.DenyIdentity = true
	if _, err := client.GetCallerIdentity(context.Background(), &sts.GetCallerIdentityInput{}); err == nil {
		t.Fatal("expected the identity request to be denied")
	}
	if got := s.IdentityCalls(); got != 2 {
		t.Errorf("got %d identity calls, want 2", got)
	}
}

func TestStartIsolatesTheEnvironment(t *testing.T) {
	t.Setenv("AWS_PROFILE", "developer")
	home := os.Getenv("HOME")
	t.Run("started", func(t *testing.T) {
		Start(t, &Server{})
		if os.Getenv("AWS_PROFILE") != "" || os.Getenv("HOME") == home {
			t.Errorf("environment leaked: AWS_PROFILE=%q HOME=%q", os.Getenv("AWS_PROFILE"), os.Getenv("HOME"))
		}
	})
	if os.Getenv("AWS_PROFILE") != "developer" || os.Getenv("HOME") != home {
		t.Error("environment was not restored")
	}
}
