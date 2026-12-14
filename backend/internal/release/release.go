// Package release publishes a content build to the serving path. A run reads
// the pointer's revision, builds from the content source, publishes the
// snapshot with a conditional pointer flip, starts an edge invalidation and
// fans the build's events out, in that order. A run whose flip finds a newer
// pointer builds again, so the newest listing wins however runs overlap; a
// failed run leaves the pointer unchanged.
package release

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/reingma/Unframed/backend/internal/content"
	"github.com/reingma/Unframed/backend/internal/event"
	"github.com/reingma/Unframed/backend/internal/publish"
	"github.com/reingma/Unframed/backend/internal/rebuild"
	"github.com/reingma/Unframed/backend/internal/s3snapshot"
)

// ErrInvalidate reports that the pointer flipped but the edge cache was not
// invalidated, so cached pages may stay stale until another run.
var ErrInvalidate = errors.New("invalidate edge cache")

// Invalidator clears the edge cache after a flip. CloudFront is the
// production implementation.
type Invalidator interface {
	// Invalidate starts clearing every cached path after buildID was
	// published and returns the request's ID. It need not wait for the
	// clearing to finish. Repeating it for one build must be harmless.
	Invalidate(ctx context.Context, buildID string) (string, error)
}

// Pipeline is one environment's path from content source to serving.
type Pipeline struct {
	Source content.Source
	// Snapshots and Bucket are where artifacts and the pointer live.
	Snapshots s3snapshot.Client
	Bucket    string
	// Edge is invalidated after each flip; nil skips invalidation.
	Edge Invalidator
	// Events receives the events of each published build; nil drops them.
	Events publish.Publisher
	// Attempts bounds the builds of one run when the pointer keeps changing
	// under it. Zero means one build.
	Attempts int
	Logger   *slog.Logger
}

// Result describes a run's last build. Published is set once its flip
// succeeded.
type Result struct {
	BuildID          string
	Envelopes        int
	ValidationErrors int
	Attempts         int
	Published        s3snapshot.Published
	Invalidation     string
	Events           int
	// FanoutErr is a failure to deliver the events. It does not fail the
	// run: the snapshot is live, and another run would rebuild it in vain.
	FanoutErr error
}

// Run builds and publishes. It returns s3snapshot.ErrPointerChanged when
// every attempt found a newer pointer, and ErrInvalidate when only the
// invalidation failed after the flip.
func (p Pipeline) Run(ctx context.Context) (Result, error) {
	attempts := max(p.Attempts, 1)
	for attempt := 1; ; attempt++ {
		result, err := p.attempt(ctx)
		result.Attempts = attempt
		if errors.Is(err, s3snapshot.ErrPointerChanged) && attempt < attempts && ctx.Err() == nil {
			p.Logger.WarnContext(ctx, "pointer changed during build; building again",
				"build_id", result.BuildID, "attempt", attempt)
			continue
		}
		return result, err
	}
}

func (p Pipeline) attempt(ctx context.Context) (Result, error) {
	base, err := s3snapshot.ReadRevision(ctx, p.Snapshots, p.Bucket)
	if err != nil {
		return Result{}, err
	}
	events := &collector{}
	snap, err := rebuild.FromSource(p.Source, events, p.Logger)(ctx)
	if err != nil {
		return Result{}, err
	}
	result := Result{BuildID: snap.BuildID(), Envelopes: snap.Envelopes(), ValidationErrors: len(snap.Diagnostics())}
	published, err := s3snapshot.Publish(ctx, p.Snapshots, p.Bucket, snap, base)
	if err != nil {
		return result, err
	}
	result.Published = published
	p.Logger.InfoContext(ctx, "snapshot published", "build_id", published.BuildID, "key", published.Key, "bytes", published.Bytes)

	if p.Edge != nil {
		id, err := p.Edge.Invalidate(ctx, snap.BuildID())
		if err != nil {
			return result, fmt.Errorf("%w after publishing %s: %w", ErrInvalidate, snap.BuildID(), err)
		}
		result.Invalidation = id
		p.Logger.InfoContext(ctx, "edge invalidation started", "build_id", snap.BuildID(), "invalidation", id)
	}

	if p.Events != nil && len(events.list) > 0 {
		result.Events = len(events.list)
		if err := p.Events.Publish(ctx, events.list); err != nil {
			result.FanoutErr = err
			p.Logger.ErrorContext(ctx, "failed to fan out build events",
				"build_id", snap.BuildID(), "events", len(events.list), "error", err)
		} else {
			p.Logger.InfoContext(ctx, "build events fanned out", "build_id", snap.BuildID(), "events", len(events.list))
		}
	}
	return result, nil
}

// collector holds a build's events until its snapshot is live, so a build
// whose flip is refused announces nothing.
type collector struct{ list []event.Event }

func (c *collector) Publish(_ context.Context, events []event.Event) error {
	c.list = append(c.list, events...)
	return nil
}
