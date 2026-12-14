package snspub

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sns/types"

	"github.com/reingma/Unframed/backend/internal/event"
)

const topic = "arn:aws:sns:sa-east-1:123456789012:unframed-test-content-events"

// fakeSNS keeps every accepted message, failing whole calls or single
// entries on request.
type fakeSNS struct {
	calls     int
	failCalls map[int]bool
	failIDs   map[string]bool // event IDs SNS rejects
	messages  []types.PublishBatchRequestEntry
}

func (f *fakeSNS) PublishBatch(_ context.Context, in *sns.PublishBatchInput, _ ...func(*sns.Options)) (*sns.PublishBatchOutput, error) {
	f.calls++
	if aws.ToString(in.TopicArn) != topic {
		return nil, errors.New("wrong topic")
	}
	if len(in.PublishBatchRequestEntries) > 10 {
		return nil, errors.New("TooManyEntriesInBatchRequest")
	}
	if f.failCalls[f.calls] {
		return nil, errors.New("throttled")
	}
	out := &sns.PublishBatchOutput{}
	seen := map[string]bool{}
	for _, entry := range in.PublishBatchRequestEntries {
		id := aws.ToString(entry.Id)
		if seen[id] {
			return nil, errors.New("BatchEntryIdsNotDistinct")
		}
		seen[id] = true
		var ev event.Event
		if err := json.Unmarshal([]byte(aws.ToString(entry.Message)), &ev); err != nil {
			return nil, err
		}
		if f.failIDs[ev.ID] {
			out.Failed = append(out.Failed, types.BatchResultErrorEntry{Id: entry.Id, Code: aws.String("InternalError"), Message: aws.String("boom")})
			continue
		}
		f.messages = append(f.messages, entry)
	}
	return out, nil
}

func events(n int) []event.Event {
	list := make([]event.Event, n)
	for i := range list {
		list[i] = event.Event{
			SchemaVersion: event.SchemaVersion, ID: fmt.Sprintf("B-%d", i+1), BuildID: "B",
			Time: time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC), Kind: event.KindArticlePublished,
			Path: fmt.Sprintf("Essays/%d.md", i), URLPath: fmt.Sprintf("/essays/%d", i),
		}
	}
	list[n-1].Kind, list[n-1].URLPath, list[n-1].Message = event.KindValidationFailed, "", "bad front matter"
	return list
}

func TestPublishSendsEachEventOnceWithItsKind(t *testing.T) {
	client := &fakeSNS{}
	want := events(25)
	if err := New(client, topic).Publish(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	if client.calls != 3 || len(client.messages) != len(want) {
		t.Fatalf("%d calls delivered %d messages, want 3 calls and %d", client.calls, len(client.messages), len(want))
	}
	for i, msg := range client.messages {
		var got event.Event
		if err := json.Unmarshal([]byte(aws.ToString(msg.Message)), &got); err != nil {
			t.Fatal(err)
		}
		if got != want[i] {
			t.Fatalf("message %d is %+v, want %+v", i, got, want[i])
		}
		if kind := aws.ToString(msg.MessageAttributes[KindAttribute].StringValue); kind != string(want[i].Kind) {
			t.Fatalf("message %d kind attribute %q, want %q", i, kind, want[i].Kind)
		}
	}
}

func TestFailuresDoNotStopOtherBatches(t *testing.T) {
	client := &fakeSNS{failCalls: map[int]bool{1: true}, failIDs: map[string]bool{"B-12": true}}
	err := New(client, topic).Publish(t.Context(), events(25))
	if err == nil || !strings.Contains(err.Error(), "11 of 25 events") {
		t.Fatalf("err %v, want 11 of 25 unpublished", err)
	}
	if client.calls != 3 || len(client.messages) != 14 {
		t.Fatalf("%d calls delivered %d messages", client.calls, len(client.messages))
	}
}

func TestCanceledPublishStops(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	client := &fakeSNS{}
	if err := New(client, topic).Publish(ctx, events(5)); !errors.Is(err, context.Canceled) || client.calls != 0 {
		t.Fatalf("err %v after %d calls", err, client.calls)
	}
}
