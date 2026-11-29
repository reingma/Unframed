// Package s3snapshot stores immutable snapshot artifacts in S3 behind a
// mutable pointer object, and serves the latest one from memory.
//
// Layout: snapshots/<build ID>.json.gz is written once and never changed;
// current.json names the artifact to serve. Publishing writes the artifact
// before flipping the pointer, so a reader never sees a pointer to a missing
// artifact.
package s3snapshot

import (
	"encoding/json/v2"
	"fmt"
	"strings"
)

// PointerKey is the one mutable object.
const PointerKey = "current.json"

// SnapshotPrefix holds the immutable artifacts.
const SnapshotPrefix = "snapshots/"

// pointerFormat versions current.json.
const pointerFormat = 1

type pointer struct {
	Format   int    `json:"format"`
	BuildID  string `json:"buildId"`
	Snapshot string `json:"snapshot"`
}

// snapshotKey is the artifact key for a build ID.
func snapshotKey(buildID string) string { return SnapshotPrefix + buildID + ".json.gz" }

func parsePointer(data []byte) (pointer, error) {
	var p pointer
	if err := json.Unmarshal(data, &p); err != nil {
		return pointer{}, fmt.Errorf("decode pointer: %w", err)
	}
	if p.Format != pointerFormat {
		return pointer{}, fmt.Errorf("unsupported pointer format %d", p.Format)
	}
	// Reject keys outside the artifact prefix so a bad pointer cannot direct
	// the reader at another object.
	if p.BuildID == "" || strings.ContainsAny(p.BuildID, "/.") || p.Snapshot != snapshotKey(p.BuildID) {
		return pointer{}, fmt.Errorf("invalid pointer to %q for build %q", p.Snapshot, p.BuildID)
	}
	return p, nil
}
