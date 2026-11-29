package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"

	"github.com/reingma/Unframed/backend/internal/api"
	"github.com/reingma/Unframed/backend/internal/content/contenttest"
	"github.com/reingma/Unframed/backend/internal/publish"
	"github.com/reingma/Unframed/backend/internal/rebuild"
	"github.com/reingma/Unframed/backend/internal/snapshot"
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

type stalledStore struct{ snapshot *snapshot.Snapshot }

func (s stalledStore) Refresh(ctx context.Context) (bool, error) {
	<-ctx.Done()
	return false, ctx.Err()
}

func (s stalledStore) Current() *snapshot.Snapshot { return s.snapshot }

func TestStalledRefreshServesSnapshotInMemory(t *testing.T) {
	snap := buildSnapshot(t)
	routes := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	ctx, cancel := context.WithTimeout(t.Context(), refreshTimeout+5*time.Second)
	defer cancel()
	start := time.Now()
	resp, _ := serve(stalledStore{snap}, routes, slog.New(slog.DiscardHandler))(ctx, events.LambdaFunctionURLRequest{RawPath: "/"})
	if resp.StatusCode != http.StatusTeapot || time.Since(start) > refreshTimeout+time.Second {
		t.Fatalf("status %d after %v", resp.StatusCode, time.Since(start))
	}
}

func TestUnavailableReloaderReportsServedSnapshot(t *testing.T) {
	snap := buildSnapshot(t)
	last := unavailableReloader{stalledStore{snap}}.Last()
	if last.Err != nil || last.BuildID != snap.BuildID() || !last.Started.Equal(snap.BuiltAt()) || last.Envelopes != snap.Envelopes() {
		t.Fatalf("last %+v, want snapshot %s", last, snap.BuildID())
	}
	if last := (unavailableReloader{stalledStore{}}).Last(); !errors.Is(last.Err, errNoSnapshot) {
		t.Fatalf("empty store last %+v", last)
	}
	if _, err := (unavailableReloader{stalledStore{snap}}).Reload(t.Context()); !errors.Is(err, api.ErrReloadUnavailable) {
		t.Fatalf("reload err %v", err)
	}
}

func buildSnapshot(t *testing.T) *snapshot.Snapshot {
	t.Helper()
	snap, err := rebuild.FromSource(contenttest.MemSource{
		".configuration": "title = \"Unframed\"\n[theme]\naccent = \"#336699\"\nbackground = \"#FFFFFF\"\ntext = \"#111111\"\n",
		"index.md":       "Home.\n",
	}, publish.NewLocal(), slog.New(slog.DiscardHandler))(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return snap
}
