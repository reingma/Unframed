// Package snspub publishes build events to an SNS topic, one message per
// event. Each message's body is the event's JSON, and its kind travels as the
// "kind" message attribute, so subscriptions can filter on it.
package snspub

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sns/types"

	"github.com/reingma/Unframed/backend/internal/event"
	"github.com/reingma/Unframed/backend/internal/publish"
)

// KindAttribute is the message attribute holding the event kind.
const KindAttribute = "kind"

// batchSize is the most entries SNS accepts per PublishBatch call.
const batchSize = 10

// Client is the SNS API the Publisher needs.
type Client interface {
	PublishBatch(ctx context.Context, in *sns.PublishBatchInput, opts ...func(*sns.Options)) (*sns.PublishBatchOutput, error)
}

// Publisher is a publish.Publisher for one topic.
type Publisher struct {
	client Client
	topic  string
}

var _ publish.Publisher = (*Publisher)(nil)

// New returns a Publisher to the topic with ARN topic.
func New(client Client, topic string) *Publisher {
	return &Publisher{client: client, topic: topic}
}

// Publish sends events in batches. A failed batch or entry does not stop the
// rest; the error counts what was not published. SNS may deliver a message
// more than once, so consumers drop duplicates by event ID.
func (p *Publisher) Publish(ctx context.Context, events []event.Event) error {
	var errs []error
	failed := 0
	for start := 0; start < len(events); start += batchSize {
		if err := ctx.Err(); err != nil {
			failed += len(events) - start
			errs = append(errs, err)
			break
		}
		batch := events[start:min(start+batchSize, len(events))]
		entries := make([]types.PublishBatchRequestEntry, len(batch))
		for i, ev := range batch {
			body, err := json.Marshal(ev)
			if err != nil {
				return fmt.Errorf("encode event %s: %w", ev.ID, err)
			}
			entries[i] = types.PublishBatchRequestEntry{
				Id:      aws.String(strconv.Itoa(i)),
				Message: aws.String(string(body)),
				MessageAttributes: map[string]types.MessageAttributeValue{
					KindAttribute: {DataType: aws.String("String"), StringValue: aws.String(string(ev.Kind))},
				},
			}
		}
		out, err := p.client.PublishBatch(ctx, &sns.PublishBatchInput{TopicArn: aws.String(p.topic), PublishBatchRequestEntries: entries})
		if err != nil {
			failed += len(batch)
			errs = append(errs, err)
			continue
		}
		for _, entry := range out.Failed {
			failed++
			errs = append(errs, fmt.Errorf("entry %s: %s: %s", aws.ToString(entry.Id), aws.ToString(entry.Code), aws.ToString(entry.Message)))
		}
	}
	if failed == 0 {
		return nil
	}
	return fmt.Errorf("%d of %d events not published: %w", failed, len(events), errors.Join(errs...))
}
