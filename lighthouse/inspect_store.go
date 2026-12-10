package lighthouse

import (
	"context"
	"encoding/json"
	"fmt"
)

// InspectStore connects the console to the App's inspect history.
type InspectStore interface {
	// recent returns summaries for the console source filter.
	recent(context.Context, string, int) (any, error)
	// byID returns a document for the console detail view.
	byID(context.Context, string) (any, bool, error)
	// ingestBatch persists records decoded from the versioned agent message.
	ingestBatch(json.RawMessage) error
}

// inspectHistory preserves the application's record and summary types across the wire.
type inspectHistory[R, S any] interface {
	// RecentInspects lists matching summaries in the App's history order.
	RecentInspects(context.Context, string, int) ([]S, error)
	// ByID returns the inspect matching the console detail route.
	ByID(context.Context, string) (R, bool, error)
	// Ingest adds one completed inspect to the App history.
	Ingest(context.Context, R) error
}
type inspectStore[R, S any] struct{ manager inspectHistory[R, S] }

// NewInspectStore binds inspect routes and agent batch ingestion to the same history.
func NewInspectStore[R, S any](manager inspectHistory[R, S]) InspectStore {
	return inspectStore[R, S]{manager}
}

// recent lists the summaries that match the console filter.
func (s inspectStore[R, S]) recent(ctx context.Context, source string, limit int) (any, error) {
	return s.manager.RecentInspects(ctx, source, limit)
}

// byID returns the original inspect document for the detail view.
func (s inspectStore[R, S]) byID(ctx context.Context, id string) (any, bool, error) {
	return s.manager.ByID(ctx, id)
}

// ingestBatch accepts versioned batches from older JSON and current MessagePack agents.
func (s inspectStore[R, S]) ingestBatch(payload json.RawMessage) error {
	if len(payload) == 0 {
		return nil
	}
	envelope, err := decodeInspectBatchPayload[R](payload)
	if err != nil {
		return err
	}
	if envelope.Version != inspectBatchEnvelopeVersion {
		return fmt.Errorf("unsupported inspect batch version: %d", envelope.Version)
	}
	for _, record := range envelope.Records {
		if err := s.manager.Ingest(context.Background(), record); err != nil {
			return err
		}
	}
	return nil
}
