package s3snapshot

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/reingma/Unframed/backend/internal/snapshot"
)

// ObjectPutter is the S3 write the publisher needs.
type ObjectPutter interface {
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
}

// Client is the S3 API a publisher needs: it reads the pointer's revision
// before building and writes the artifact and pointer after.
type Client interface {
	ObjectGetter
	ObjectPutter
}

// ErrPointerChanged reports that another publisher flipped the pointer after
// this one read its revision. The pointer is left as the other publisher set
// it; build again from a fresh revision to publish newer content.
var ErrPointerChanged = errors.New("pointer changed since its revision was read")

// Revision identifies the pointer a publish may replace. The zero Revision
// means there is no pointer yet, so a publish with it never overwrites one.
type Revision struct{ etag string }

// ReadRevision returns the pointer's current revision. Read it before
// listing the content, so a publish never replaces a pointer to newer content.
func ReadRevision(ctx context.Context, client ObjectGetter, bucket string) (Revision, error) {
	out, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(PointerKey)})
	if hasStatus(err, 404) {
		return Revision{}, nil
	}
	if err != nil {
		return Revision{}, fmt.Errorf("read %s revision: %w", PointerKey, err)
	}
	out.Body.Close()
	etag := aws.ToString(out.ETag)
	if etag == "" {
		return Revision{}, fmt.Errorf("read %s revision: no ETag", PointerKey)
	}
	return Revision{etag: etag}, nil
}

// Published describes one published snapshot.
type Published struct {
	BuildID string
	Key     string
	Bytes   int
}

// Publish uploads snap as an immutable artifact, then points current.json at
// it if the pointer is still at base. The artifact upload refuses to
// overwrite an existing key, and the pointer is written only after it
// succeeds. When the pointer moved past base, Publish returns
// ErrPointerChanged and the artifact stays unreferenced.
func Publish(ctx context.Context, client ObjectPutter, bucket string, snap *snapshot.Snapshot, base Revision) (Published, error) {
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
	in := &s3.PutObjectInput{
		Bucket:      aws.String(bucket),
		Key:         aws.String(PointerKey),
		Body:        bytes.NewReader(ptr),
		ContentType: aws.String("application/json"),
	}
	if base.etag == "" {
		in.IfNoneMatch = aws.String("*")
	} else {
		in.IfMatch = aws.String(base.etag)
	}
	if _, err := client.PutObject(ctx, in); err != nil {
		// 412: the pointer no longer matches base. 409: a concurrent
		// conditional write to it won.
		if hasStatus(err, 412) || hasStatus(err, 409) {
			return Published{}, fmt.Errorf("flip %s: %w: %w", PointerKey, ErrPointerChanged, err)
		}
		return Published{}, fmt.Errorf("flip %s: %w", PointerKey, err)
	}
	return Published{BuildID: snap.BuildID(), Key: key, Bytes: len(data)}, nil
}
