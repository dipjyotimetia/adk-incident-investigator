// Package queue publishes outbox events to Kafka when brokers are configured.
package queue

import (
	"context"
	"strings"
	"time"

	"github.com/segmentio/kafka-go"
)

// Publisher writes one topic.
type Publisher struct {
	w *kafka.Writer
}

// New opens a writer. brokers is a comma-separated list.
func New(brokers, topic string) *Publisher {
	raw := strings.Split(brokers, ",")
	parts := make([]string, 0, len(raw))
	for _, b := range raw {
		if b = strings.TrimSpace(b); b != "" {
			parts = append(parts, b)
		}
	}
	return &Publisher{w: &kafka.Writer{
		Addr:                   kafka.TCP(parts...),
		Topic:                  topic,
		Balancer:               &kafka.LeastBytes{},
		RequiredAcks:           kafka.RequireOne,
		AllowAutoTopicCreation: true,
		BatchTimeout:           20 * time.Millisecond,
	}}
}

// Publish sends one record. The event id is the key so duplicates stay on one partition.
func (p *Publisher) Publish(ctx context.Context, eventType, eventID string, payload []byte) error {
	return p.w.WriteMessages(ctx, kafka.Message{
		Key:   []byte(eventID),
		Value: payload,
		Headers: []kafka.Header{
			{Key: "event_type", Value: []byte(eventType)},
		},
	})
}

// Close flushes the writer.
func (p *Publisher) Close() error { return p.w.Close() }
