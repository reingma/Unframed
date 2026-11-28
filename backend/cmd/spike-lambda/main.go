// Command spike-lambda is the ENG-55 throwaway Go Lambda: it serves the API
// from the snapshot an S3 pointer names, invoked directly by Next.js.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-lambda-go/lambdacontext"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/reingma/Unframed/backend/internal/api"
	"github.com/reingma/Unframed/backend/internal/rebuild"
	"github.com/reingma/Unframed/backend/internal/router"
)

type noReload struct{}

func (noReload) Reload(context.Context) (rebuild.Outcome, error) {
	return rebuild.Outcome{}, errors.New("reload is disabled in the spike")
}
func (noReload) Last() rebuild.Outcome { return rebuild.Outcome{} }

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	initStart := time.Now()
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		logger.Error("load AWS config", "error", err)
		os.Exit(1)
	}
	store := &s3Store{client: s3.NewFromConfig(cfg), bucket: os.Getenv("SNAPSHOT_BUCKET"), logger: logger}
	t, err := store.Refresh(context.Background())
	logger.Info("init", "pointer_ms", ms(t.Pointer), "load_ms", ms(t.Load), "snapshot_bytes", t.Bytes, "init_ms", ms(time.Since(initStart)), "error", errString(err))

	handler := api.Observe(router.New(api.New(store, noReload{}, api.Token{}, api.Token{}, logger)), logger)
	cold := true
	lambda.Start(func(ctx context.Context, req events.LambdaFunctionURLRequest) (events.LambdaFunctionURLResponse, error) {
		start := time.Now()
		t, err := store.Refresh(ctx)
		awsID := ""
		if lc, ok := lambdacontext.FromContext(ctx); ok {
			awsID = lc.AwsRequestID
		}
		var resp events.LambdaFunctionURLResponse
		if store.Current() == nil {
			resp = events.LambdaFunctionURLResponse{StatusCode: http.StatusServiceUnavailable, Headers: map[string]string{"Content-Type": "application/json"}, Body: `{"error":"no snapshot loaded"}`}
		} else {
			resp, err = serveEvent(ctx, handler, req)
		}
		logger.Info("invoke",
			"aws_request_id", awsID,
			"request_id", req.Headers["x-request-id"],
			"cf_id", req.Headers["x-amz-cf-id"],
			"cold", cold,
			"pointer_ms", ms(t.Pointer),
			"reloaded", t.Reloaded,
			"load_ms", ms(t.Load),
			"handler_ms", ms(time.Since(start)),
			"status", resp.StatusCode,
			"error", errString(err),
		)
		cold = false
		return resp, nil
	})
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
