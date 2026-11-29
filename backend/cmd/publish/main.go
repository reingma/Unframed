// Command publish builds a content directory and publishes the snapshot to an
// environment's S3 snapshot bucket: artifact first, then the pointer.
package main

import (
	"context"
	"encoding/json/v2"
	"flag"
	"fmt"
	"log/slog"
	"os"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/reingma/Unframed/backend/internal/content"
	"github.com/reingma/Unframed/backend/internal/publish"
	"github.com/reingma/Unframed/backend/internal/rebuild"
	"github.com/reingma/Unframed/backend/internal/s3snapshot"
)

func main() {
	root := flag.String("content", "", "content directory to build")
	bucket := flag.String("bucket", "", "snapshot bucket")
	flag.Parse()
	if *root == "" || *bucket == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(context.Background(), *root, *bucket); err != nil {
		fmt.Fprintln(os.Stderr, "publish:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, root, bucket string) error {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	source, err := content.OpenFS(root)
	if err != nil {
		return err
	}
	defer source.Close()
	snap, err := rebuild.FromSource(source, publish.NewLocal(), logger)(ctx)
	if err != nil {
		return err
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return err
	}
	published, err := s3snapshot.Publish(ctx, s3.NewFromConfig(cfg), bucket, snap)
	if err != nil {
		return err
	}
	return json.MarshalWrite(os.Stdout, map[string]any{
		"buildId":     published.BuildID,
		"key":         published.Key,
		"bytes":       published.Bytes,
		"envelopes":   snap.Envelopes(),
		"diagnostics": len(snap.Diagnostics()),
	})
}
