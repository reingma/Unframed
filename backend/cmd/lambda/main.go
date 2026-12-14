// Command lambda serves the content API as an AWS Lambda function. The
// Next.js server invokes it with Function URL events through Lambda Invoke;
// it has no public URL. It serves the snapshot the S3 pointer names, and
// admin reload queues a build for the build Lambda.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-lambda-go/lambdacontext"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"

	"github.com/reingma/Unframed/backend/internal/api"
	"github.com/reingma/Unframed/backend/internal/lambdaurl"
	"github.com/reingma/Unframed/backend/internal/rebuild"
	"github.com/reingma/Unframed/backend/internal/router"
	"github.com/reingma/Unframed/backend/internal/s3snapshot"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	handler, err := initialize(context.Background(), logger)
	if err != nil {
		logger.Error("lambda init failed", "error", err)
		os.Exit(1)
	}
	lambda.Start(handler)
}

type parameterGetter interface {
	GetParameter(ctx context.Context, in *ssm.GetParameterInput, opts ...func(*ssm.Options)) (*ssm.GetParameterOutput, error)
}

func initialize(ctx context.Context, logger *slog.Logger) (func(context.Context, events.LambdaFunctionURLRequest) (events.LambdaFunctionURLResponse, error), error) {
	bucket := os.Getenv("SNAPSHOT_BUCKET")
	if bucket == "" {
		return nil, errors.New("SNAPSHOT_BUCKET is not set")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("load AWS config: %w", err)
	}
	preview, admin, err := loadTokens(ctx, ssm.NewFromConfig(cfg), os.Getenv("PREVIEW_TOKEN_PARAMETER"), os.Getenv("ADMIN_TOKEN_PARAMETER"))
	if err != nil {
		return nil, err
	}
	logger.Info("lambda configured", "preview", preview, "admin", admin)

	store := s3snapshot.NewStore(s3.NewFromConfig(cfg), bucket, logger)
	// A failed first load is logged by the store; requests retry it.
	store.Refresh(ctx)
	reloads := queueReloader{snapshots: store, logger: logger}
	if url := os.Getenv("BUILD_QUEUE_URL"); url != "" {
		reloads.queue, reloads.url = sqs.NewFromConfig(cfg), url
	}
	routes := api.Observe(router.New(api.New(store, reloads, preview, admin, logger)), logger)
	return serve(store, routes, logger), nil
}

// loadTokens reads the SecureString token parameters. An unnamed or missing
// parameter is the zero Token, which disables what it gates. As on the local
// server, the two tokens must differ.
func loadTokens(ctx context.Context, params parameterGetter, previewName, adminName string) (api.Token, api.Token, error) {
	preview, err := loadParameter(ctx, params, previewName)
	if err != nil {
		return api.Token{}, api.Token{}, fmt.Errorf("preview token: %w", err)
	}
	admin, err := loadParameter(ctx, params, adminName)
	if err != nil {
		return api.Token{}, api.Token{}, fmt.Errorf("admin token: %w", err)
	}
	previewToken, err := api.ParseToken(preview)
	if err != nil {
		return api.Token{}, api.Token{}, fmt.Errorf("preview token: %w", err)
	}
	adminToken, err := api.ParseToken(admin)
	if err != nil {
		return api.Token{}, api.Token{}, fmt.Errorf("admin token: %w", err)
	}
	if preview != "" && preview == admin {
		return api.Token{}, api.Token{}, errors.New("preview and admin tokens must differ")
	}
	return previewToken, adminToken, nil
}

func loadParameter(ctx context.Context, params parameterGetter, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	out, err := params.GetParameter(ctx, &ssm.GetParameterInput{Name: aws.String(name), WithDecryption: aws.Bool(true)})
	var missing *ssmtypes.ParameterNotFound
	if errors.As(err, &missing) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get parameter %s: %w", name, err)
	}
	return aws.ToString(out.Parameter.Value), nil
}

// refreshTimeout bounds the per-request pointer check and any reload, so a
// stalled S3 call falls back to the snapshot in memory well within the
// function timeout.
const refreshTimeout = 2 * time.Second

type refresher interface {
	Refresh(ctx context.Context) (bool, error)
	api.Snapshots
}

// serve checks the pointer on every request, then routes it. Until a
// snapshot has loaded, every request is 503. After a failed check, the
// snapshot in memory answers and the response is marked stale.
func serve(store refresher, routes http.Handler, logger *slog.Logger) func(context.Context, events.LambdaFunctionURLRequest) (events.LambdaFunctionURLResponse, error) {
	return func(ctx context.Context, req events.LambdaFunctionURLRequest) (events.LambdaFunctionURLResponse, error) {
		start := time.Now()
		refreshCtx, cancel := context.WithTimeout(ctx, refreshTimeout)
		reloaded, refreshErr := store.Refresh(refreshCtx)
		cancel()
		pointer := time.Since(start)
		var resp events.LambdaFunctionURLResponse
		if store.Current() == nil {
			resp = events.LambdaFunctionURLResponse{
				StatusCode: http.StatusServiceUnavailable,
				Headers:    map[string]string{"Content-Type": "application/json"},
				Body:       `{"error":"no snapshot available"}`,
			}
		} else {
			resp = lambdaurl.Serve(ctx, routes, req)
			if refreshErr != nil {
				if resp.Headers == nil {
					resp.Headers = map[string]string{}
				}
				resp.Headers[api.SnapshotStaleHeader] = "1"
			}
		}
		awsRequestID := ""
		if lc, ok := lambdacontext.FromContext(ctx); ok {
			awsRequestID = lc.AwsRequestID
		}
		// The request ID is the validated one the router echoed; the raw
		// header is untrusted and never logged.
		logger.InfoContext(ctx, "invoke completed",
			"aws_request_id", awsRequestID,
			"request_id", resp.Headers[api.RequestIDHeader],
			"status", resp.StatusCode,
			"snapshot_reloaded", reloaded,
			"snapshot_stale", refreshErr != nil,
			"pointer_check", pointer,
			"duration", time.Since(start),
		)
		return resp, nil
	}
}

var errNoSnapshot = errors.New("no snapshot available")

// triggerPublish names a snapshot that a publisher wrote to S3.
const triggerPublish rebuild.Trigger = "publish"

// reloadMessage asks the build Lambda for a build. The build reads only the
// message's arrival; the trigger names it in the build's log.
const reloadMessage = `{"trigger":"reload"}`

type queueSender interface {
	SendMessage(ctx context.Context, in *sqs.SendMessageInput, opts ...func(*sqs.Options)) (*sqs.SendMessageOutput, error)
}

// queueReloader queues reloads for the build Lambda, which publishes a
// snapshot the next pointer check serves. Without a queue, reload is
// unavailable. Its last build is the published snapshot currently served.
type queueReloader struct {
	snapshots api.Snapshots
	queue     queueSender
	url       string
	logger    *slog.Logger
}

func (r queueReloader) Reload(ctx context.Context) (rebuild.Outcome, error) {
	if r.queue == nil {
		return rebuild.Outcome{}, api.ErrReloadUnavailable
	}
	out, err := r.queue.SendMessage(ctx, &sqs.SendMessageInput{QueueUrl: aws.String(r.url), MessageBody: aws.String(reloadMessage)})
	if err != nil {
		r.logger.ErrorContext(ctx, "failed to queue reload build", "error", err)
		return rebuild.Outcome{}, fmt.Errorf("%w: queue build: %w", api.ErrReloadUnavailable, err)
	}
	r.logger.InfoContext(ctx, "reload build queued", "message_id", aws.ToString(out.MessageId))
	return rebuild.Outcome{Trigger: rebuild.TriggerReload, Queued: true}, nil
}

func (r queueReloader) Last() rebuild.Outcome {
	snap := r.snapshots.Current()
	if snap == nil {
		return rebuild.Outcome{Trigger: triggerPublish, Err: errNoSnapshot}
	}
	return rebuild.Outcome{
		Trigger:          triggerPublish,
		Started:          snap.BuiltAt(),
		BuildID:          snap.BuildID(),
		Envelopes:        snap.Envelopes(),
		ValidationErrors: len(snap.Diagnostics()),
	}
}
