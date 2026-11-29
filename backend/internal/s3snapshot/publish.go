package s3snapshot

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/reingma/Unframed/backend/internal/snapshot"
)

// ObjectPutter is the S3 write the publisher needs.
type ObjectPutter interface {
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
}

// Published describes one published snapshot.
type Published struct {
	BuildID string
	Key     string
	Bytes   int
}

// Publish uploads snap as an immutable artifact, then points current.json at
// it. The artifact upload refuses to overwrite an existing key, and the
// pointer is written only after it succeeds.
func Publish(ctx context.Context, client ObjectPutter, bucket string, snap *snapshot.Snapshot) (Published, error) {
	data, err := snap.MarshalArtifact()
	if err != nil {
		return Published{}, err
	}
	key := snapshotKey(snap.BuildID())
	if _, err := client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(bucket),
		Key:         aws.String(key),
		Body:        bytes.NewReader(data),
		ContentType: aws.String("application/gzip"),
		IfNoneMatch: aws.String("*"),
	}); err != nil {
		return Published{}, fmt.Errorf("upload %s: %w", key, err)
	}
	ptr, err := json.Marshal(pointer{Format: pointerFormat, BuildID: snap.BuildID(), Snapshot: key})
	if err != nil {
		return Published{}, err
	}
	if _, err := client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(bucket),
		Key:         aws.String(PointerKey),
		Body:        bytes.NewReader(ptr),
		ContentType: aws.String("application/json"),
	}); err != nil {
		return Published{}, fmt.Errorf("flip %s: %w", PointerKey, err)
	}
	return Published{BuildID: snap.BuildID(), Key: key, Bytes: len(data)}, nil
}
