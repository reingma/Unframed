// Command build is the build Lambda. The build queue invokes it with batches
// of S3 content events, reload requests and deploy rebuilds. Any batch runs
// one full build from the content bucket, which re-lists the bucket, so
// duplicate and out-of-order messages are harmless. The build publishes the
// snapshot with a conditional pointer flip, invalidates the distribution and
// fans its events out to SNS. A failed build fails the batch, which the queue
// retries and then moves to its failure queue.
package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sns"

	"github.com/reingma/Unframed/backend/internal/content/s3source"
	"github.com/reingma/Unframed/backend/internal/publish/snspub"
	"github.com/reingma/Unframed/backend/internal/release"
)

// attempts bounds builds per invocation when other publishes keep moving the
// pointer, so contention does not use up the queue's retries.
const attempts = 3

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	handler, err := initialize(context.Background(), logger)
	if err != nil {
		logger.Error("lambda init failed", "error", err)
		os.Exit(1)
	}
	lambda.Start(handler)
}

func initialize(ctx context.Context, logger *slog.Logger) (func(context.Context, events.SQSEvent) error, error) {
	env := map[string]string{}
	for _, name := range []string{"CONTENT_BUCKET", "SNAPSHOT_BUCKET", "DISTRIBUTION_ID", "EVENTS_TOPIC_ARN"} {
		if env[name] = os.Getenv(name); env[name] == "" {
			return nil, fmt.Errorf("%s is not set", name)
		}
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("load AWS config: %w", err)
	}
	s3c := s3.NewFromConfig(cfg)
	pipeline := release.Pipeline{
		Source:    s3source.New(s3c, env["CONTENT_BUCKET"], logger),
		Snapshots: s3c,
		Bucket:    env["SNAPSHOT_BUCKET"],
		Edge:      distribution{client: cloudfront.NewFromConfig(cfg), id: env["DISTRIBUTION_ID"]},
		Events:    snspub.New(sns.NewFromConfig(cfg), env["EVENTS_TOPIC_ARN"]),
		Attempts:  attempts,
		Logger:    logger,
	}
	return handle(pipeline.Run, logger), nil
}

// handle runs one build per batch. It logs what requested the build; the
// messages' contents do not change what is built.
func handle(run func(context.Context) (release.Result, error), logger *slog.Logger) func(context.Context, events.SQSEvent) error {
	return func(ctx context.Context, batch events.SQSEvent) error {
		requests := classify(batch.Records)
		logger.InfoContext(ctx, "build started", "messages", len(batch.Records),
			"content_changes", requests.contentChanges, "reloads", requests.reloads,
			"deploys", requests.deploys, "other", requests.other)
		result, err := run(ctx)
		if err != nil {
			logger.ErrorContext(ctx, "build failed", "build_id", result.BuildID, "attempts", result.Attempts, "error", err)
			return err
		}
		logger.InfoContext(ctx, "build released", "build_id", result.BuildID, "attempts", result.Attempts,
			"envelopes", result.Envelopes, "validation_errors", result.ValidationErrors,
			"invalidation", result.Invalidation, "events", result.Events, "fanout_failed", result.FanoutErr != nil)
		return nil
	}
}

type requests struct{ contentChanges, reloads, deploys, other int }

// message covers the queue's message shapes: S3 event notifications, S3's
// test event when the notification is configured, and {"trigger": ...}
// requests from reload and deploys.
type message struct {
	Records []struct {
		EventSource string `json:"eventSource"`
	} `json:"Records"`
	Trigger string `json:"trigger"`
}

func classify(records []events.SQSMessage) requests {
	var r requests
	for _, record := range records {
		var m message
		err := json.Unmarshal([]byte(record.Body), &m)
		switch {
		case err != nil:
			r.other++
		case len(m.Records) > 0 && m.Records[0].EventSource == "aws:s3":
			r.contentChanges += len(m.Records)
		case m.Trigger == "reload":
			r.reloads++
		case m.Trigger == "deploy":
			r.deploys++
		default:
			r.other++
		}
	}
	return r
}

type invalidationCreator interface {
	CreateInvalidation(ctx context.Context, in *cloudfront.CreateInvalidationInput, opts ...func(*cloudfront.Options)) (*cloudfront.CreateInvalidationOutput, error)
}

// distribution invalidates every path of one CloudFront distribution.
type distribution struct {
	client invalidationCreator
	id     string
}

// Invalidate uses the build ID as caller reference, so CloudFront treats a
// retry for the same build as the same invalidation.
func (d distribution) Invalidate(ctx context.Context, buildID string) (string, error) {
	out, err := d.client.CreateInvalidation(ctx, &cloudfront.CreateInvalidationInput{
		DistributionId: aws.String(d.id),
		InvalidationBatch: &cftypes.InvalidationBatch{
			CallerReference: aws.String(buildID),
			Paths:           &cftypes.Paths{Quantity: aws.Int32(1), Items: []string{"/*"}},
		},
	})
	if err != nil {
		return "", err
	}
	if out.Invalidation == nil {
		return "", errors.New("no invalidation in response")
	}
	return aws.ToString(out.Invalidation.Id), nil
}
