// Command publish builds a content directory or an environment's content
// bucket and publishes the snapshot to its S3 snapshot bucket: artifact first,
// then the pointer.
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
	"github.com/reingma/Unframed/backend/internal/content/s3source"
	"github.com/reingma/Unframed/backend/internal/publish"
	"github.com/reingma/Unframed/backend/internal/rebuild"
	"github.com/reingma/Unframed/backend/internal/s3snapshot"
)

func main() {
	root := flag.String("content", "", "content directory to build")
	contentBucket := flag.String("content-bucket", "", "content bucket to build, instead of -content")
	bucket := flag.String("bucket", "", "snapshot bucket")
	flag.Parse()
	if (*root == "") == (*contentBucket == "") || *bucket == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(context.Background(), *root, *contentBucket, *bucket); err != nil {
		fmt.Fprintln(os.Stderr, "publish:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, root, contentBucket, bucket string) error {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return err
	}
	client := s3.NewFromConfig(cfg)
	var source content.Source
	if contentBucket != "" {
		source = s3source.New(client, contentBucket, logger)
	} else {
		dir, err := content.OpenFS(root)
		if err != nil {
			return err
		}
		defer dir.Close()
		source = dir
	}
	snap, err := rebuild.FromSource(source, publish.NewLocal(), logger)(ctx)
	if err != nil {
		return err
	}
	published, err := s3snapshot.Publish(ctx, client, bucket, snap)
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
