package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudfront/types"

	"github.com/reingma/Unframed/backend/internal/release"
)

const s3Event = `{"Records":[{"eventSource":"aws:s3","eventName":"ObjectCreated:Put"},{"eventSource":"aws:s3","eventName":"ObjectRemoved:Delete"}]}`

func TestBatchRunsOneBuildWhateverItsMessages(t *testing.T) {
	for _, bodies := range [][]string{
		{s3Event, s3Event, s3Event},
		{`{"trigger":"reload"}`, `{"trigger":"deploy"}`},
		{`{"Service":"Amazon S3","Event":"s3:TestEvent"}`, `not json`},
	} {
		var batch events.SQSEvent
		for _, body := range bodies {
			batch.Records = append(batch.Records, events.SQSMessage{Body: body})
		}
		runs := 0
		run := func(context.Context) (release.Result, error) {
			runs++
			return release.Result{BuildID: "B"}, nil
		}
		if err := handle(run, slog.New(slog.DiscardHandler))(t.Context(), batch); err != nil || runs != 1 {
			t.Fatalf("%v: %d runs, err %v", bodies, runs, err)
		}
	}
}

func TestFailedBuildFailsBatch(t *testing.T) {
	boom := errors.New("boom")
	var logs bytes.Buffer
	run := func(context.Context) (release.Result, error) { return release.Result{}, boom }
	batch := events.SQSEvent{Records: []events.SQSMessage{{Body: s3Event}}}
	if err := handle(run, slog.New(slog.NewJSONHandler(&logs, nil)))(t.Context(), batch); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
	if !strings.Contains(logs.String(), `"content_changes":2`) || !strings.Contains(logs.String(), "build failed") {
		t.Fatalf("logs:\n%s", logs.String())
	}
}

func TestClassify(t *testing.T) {
	got := classify([]events.SQSMessage{
		{Body: s3Event}, {Body: `{"trigger":"reload"}`}, {Body: `{"trigger":"deploy"}`},
		{Body: `{"Service":"Amazon S3","Event":"s3:TestEvent"}`}, {Body: `[`},
	})
	if want := (requests{contentChanges: 2, reloads: 1, deploys: 1, other: 2}); got != want {
		t.Fatalf("classified %+v, want %+v", got, want)
	}
}

type fakeCloudFront struct {
	in *cloudfront.CreateInvalidationInput
}

func (f *fakeCloudFront) CreateInvalidation(_ context.Context, in *cloudfront.CreateInvalidationInput, _ ...func(*cloudfront.Options)) (*cloudfront.CreateInvalidationOutput, error) {
	f.in = in
	return &cloudfront.CreateInvalidationOutput{Invalidation: &cftypes.Invalidation{Id: aws.String("I1")}}, nil
}

func TestInvalidateClearsEveryPathOncePerBuild(t *testing.T) {
	client := &fakeCloudFront{}
	id, err := distribution{client: client, id: "E1"}.Invalidate(t.Context(), "B1")
	if err != nil || id != "I1" {
		t.Fatalf("id %q err %v", id, err)
	}
	batch := client.in.InvalidationBatch
	if aws.ToString(client.in.DistributionId) != "E1" || aws.ToString(batch.CallerReference) != "B1" ||
		aws.ToInt32(batch.Paths.Quantity) != 1 || batch.Paths.Items[0] != "/*" {
		t.Fatalf("request %+v", client.in)
	}
}
