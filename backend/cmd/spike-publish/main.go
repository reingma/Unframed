// Command spike-publish builds a content tree into a snapshot artifact,
// uploads it and flips the S3 pointer. ENG-55 spike only.
package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/reingma/Unframed/backend/internal/build"
	"github.com/reingma/Unframed/backend/internal/content"
	"github.com/reingma/Unframed/backend/internal/publish"
	"github.com/reingma/Unframed/backend/internal/snapshot"
)

func main() {
	root := flag.String("content", "", "content directory")
	bucket := flag.String("bucket", "", "snapshot bucket")
	flag.Parse()
	if err := run(*root, *bucket); err != nil {
		fmt.Fprintln(os.Stderr, "spike-publish:", err)
		os.Exit(1)
	}
}

func run(root, bucket string) error {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	start := time.Now()
	source, err := content.OpenFS(root)
	if err != nil {
		return err
	}
	defer source.Close()
	result, err := build.Build(ctx, source, publish.NewLocal(), logger)
	if result == nil {
		return err
	}
	snap, err := snapshot.New(result, time.Now().UTC())
	if err != nil {
		return err
	}
	data, err := snap.MarshalArtifact()
	if err != nil {
		return err
	}
	built := time.Since(start)

	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return err
	}
	client := s3.NewFromConfig(cfg)
	key := "snapshots/" + snap.BuildID() + ".json.gz"
	start = time.Now()
	if _, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String(key), Body: bytes.NewReader(data)}); err != nil {
		return fmt.Errorf("upload snapshot: %w", err)
	}
	uploaded := time.Since(start)
	ptr, _ := json.Marshal(map[string]string{"snapshot": key})
	start = time.Now()
	if _, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String("current.json"), Body: bytes.NewReader(ptr), ContentType: aws.String("application/json")}); err != nil {
		return fmt.Errorf("flip pointer: %w", err)
	}
	out, _ := json.Marshal(map[string]any{
		"build_id": snap.BuildID(), "envelopes": snap.Envelopes(), "snapshot_bytes": len(data),
		"build_ms": built.Milliseconds(), "upload_ms": uploaded.Milliseconds(), "flip_ms": time.Since(start).Milliseconds(),
	})
	fmt.Println(string(out))
	return nil
}
