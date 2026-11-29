package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

const (
	previewValue = "preview-0123456789abcdefghijklmnopqrstu"
	adminValue   = "admin-0123456789abcdefghijklmnopqrstuvw"
)

type fakeParameters map[string]string

func (f fakeParameters) GetParameter(_ context.Context, in *ssm.GetParameterInput, _ ...func(*ssm.Options)) (*ssm.GetParameterOutput, error) {
	if !aws.ToBool(in.WithDecryption) {
		return nil, errors.New("read without decryption")
	}
	v, ok := f[aws.ToString(in.Name)]
	if !ok {
		return nil, &ssmtypes.ParameterNotFound{}
	}
	return &ssm.GetParameterOutput{Parameter: &ssmtypes.Parameter{Value: aws.String(v)}}, nil
}

func TestLoadTokens(t *testing.T) {
	for name, tc := range map[string]struct {
		params  fakeParameters
		wantErr string
	}{
		"both set":      {fakeParameters{"/p": previewValue, "/a": adminValue}, ""},
		"missing":       {fakeParameters{}, ""},
		"equal":         {fakeParameters{"/p": previewValue, "/a": previewValue}, "must differ"},
		"invalid":       {fakeParameters{"/p": "short"}, "preview token"},
		"invalid admin": {fakeParameters{"/a": "has space 0123456789abcdefghijklmnopq"}, "admin token"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := loadTokens(t.Context(), tc.params, "/p", "/a")
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("err %v, want %q", err, tc.wantErr)
			}
			if err != nil && (strings.Contains(err.Error(), previewValue) || strings.Contains(err.Error(), adminValue)) {
				t.Fatalf("error reveals a token: %v", err)
			}
		})
	}
}
