package lighthouse

import (
	"context"
	"log"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/goforj/env/v2"
	"github.com/google/uuid"
)

const (
	defaultInspectBufferSize     = 4096
	defaultInspectFlushBatchSize = 100
	defaultInspectFlushInterval  = time.Second
)

// InspectMetrics receives optional measurements from the outbound inspect queue.
type InspectMetrics interface {
	// RecordLighthouseInspectBufferDepth samples queued records for this process.
	RecordLighthouseInspectBufferDepth(source string, depth int)
	// RecordLighthouseInspectDropped counts records lost before delivery.
	RecordLighthouseInspectDropped(source, reason string, count int)
	// RecordLighthouseInspectFlush records batch size, latency and delivery failures.
	RecordLighthouseInspectFlush(source string, batchSize int, duration time.Duration, err error)
}

// inspectRecord supplies a detached snapshot that the asynchronous publisher can retain.
type inspectRecord[R any] interface {
	// LighthouseRecord detaches the App record and fills its agent identity.
	LighthouseRecord(AgentInfo) R
}

// InspectPublisher buffers finished inspects and flushes them to Lighthouse in batches.
type InspectPublisher[R inspectRecord[R]] struct {
	agent          *Agent
	identity       AgentInfo
	metrics        InspectMetrics
	buffer         chan *R
	flushInterval  time.Duration
	flushBatchSize int
	dropped        atomic.Uint64
	lastDropLogAt  atomic.Int64
}

// NewInspectPublisher creates a new Lighthouse inspect publisher.
func NewInspectPublisher[R inspectRecord[R]](agent *Agent, metricsManager InspectMetrics) *InspectPublisher[R] {
	bufferSize := env.GetInt("LIGHTHOUSE_INSPECT_BUFFER_SIZE", strconv.Itoa(defaultInspectBufferSize))
	if bufferSize <= 0 {
		bufferSize = defaultInspectBufferSize
	}
	batchSize := env.GetInt("LIGHTHOUSE_INSPECT_FLUSH_BATCH_SIZE", strconv.Itoa(defaultInspectFlushBatchSize))
	if batchSize <= 0 {
		batchSize = defaultInspectFlushBatchSize
	}
	flushInterval := defaultInspectFlushInterval
	if raw := strings.TrimSpace(env.Get("LIGHTHOUSE_INSPECT_FLUSH_INTERVAL", "")); raw != "" {
		if parsed, err := time.ParseDuration(raw); err == nil && parsed > 0 {
			flushInterval = parsed
		}
	}
	return &InspectPublisher[R]{
		agent: agent,
		identity: normalizeAgentInfo(AgentInfo{
			Source:     agent.config.Source,
			App:        agent.config.App,
			InstanceID: agent.config.InstanceID,
			Host:       agent.config.Host,
		}),
		metrics:        metricsManager,
		buffer:         make(chan *R, bufferSize),
		flushInterval:  flushInterval,
		flushBatchSize: batchSize,
	}
}

// Publish enqueues a finished inspect for async Lighthouse delivery.
func (p *InspectPublisher[R]) Publish(record R) {
	if p == nil || p.agent == nil {
		return
	}
	if !p.agent.InspectActive() {
		return
	}
	copyRecord := record.LighthouseRecord(p.identity)
	select {
	case p.buffer <- &copyRecord:
		p.recordDepth()
	default:
		p.dropped.Add(1)
		p.recordDrop("buffer_full", 1)
		p.logDrop("buffer_full")
	}
}

// Start begins the background flusher.
func (p *InspectPublisher[R]) Start(ctx context.Context) {
	if p == nil || p.agent == nil {
		return
	}
	ticker := time.NewTicker(p.flushInterval)
	defer ticker.Stop()

	batch := make([]*R, 0, p.flushBatchSize)
	flush := func() {
		if len(batch) > 0 && p.flush(batch) {
			clear(batch)
			batch = batch[:0]
		}
	}
	for {
		// A failed full batch stays pending. Apply backpressure at the bounded input queue until it can be sent.
		input := p.buffer
		if len(batch) == p.flushBatchSize {
			input = nil
		}
		select {
		case <-ctx.Done():
			flush()
			return
		case record := <-input:
			batch = append(batch, record)
			batch = p.drainBufferedRecords(batch)
			if len(batch) == p.flushBatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

// drainBufferedRecords fills the current batch without blocking the publisher loop.
func (p *InspectPublisher[R]) drainBufferedRecords(batch []*R) []*R {
	for len(batch) < p.flushBatchSize {
		select {
		case record := <-p.buffer:
			if record != nil {
				batch = append(batch, record)
			}
		default:
			return batch
		}
	}
	return batch
}

// flush returns false when the batch should be retried after reconnecting.
func (p *InspectPublisher[R]) flush(batch []*R) bool {
	if len(batch) == 0 || p.agent == nil {
		return true
	}
	if !p.agent.InspectActive() {
		return true
	}
	startedAt := time.Now()
	records := make([]R, 0, len(batch))
	for _, record := range batch {
		if record != nil {
			records = append(records, *record)
		}
	}
	if len(records) == 0 {
		return true
	}
	raw, err := encodeInspectBatchPayload(InspectBatchEnvelope[R]{
		Version: inspectBatchEnvelopeVersion,
		Records: records,
	})
	if err != nil {
		p.dropped.Add(uint64(len(records)))
		p.recordDrop("marshal", len(records))
		p.logDrop("marshal")
		p.recordFlush(len(records), time.Since(startedAt), err)
		return true
	}

	if err := p.agent.writeIfConnected(Message{
		Type:    "inspect-batch",
		ID:      uuid.NewString(),
		Source:  p.agent.config.Source,
		Payload: raw,
	}); err != nil {
		p.recordFlush(len(records), time.Since(startedAt), err)
		return false
	}
	p.recordDepth()
	p.recordFlush(len(records), time.Since(startedAt), nil)
	return true
}

// logDrop limits queue overflow diagnostics during sustained backpressure.
func (p *InspectPublisher[R]) logDrop(reason string) {
	now := time.Now().Unix()
	last := p.lastDropLogAt.Load()
	if last != 0 && now-last < 30 {
		return
	}
	if !p.lastDropLogAt.CompareAndSwap(last, now) {
		return
	}
	log.Printf("lighthouse inspect drop; reason=%s dropped_total=%d", reason, p.dropped.Load())
}

// recordDepth reports publisher pressure only when this App participates in project Metrics.
func (p *InspectPublisher[R]) recordDepth() {
	if p == nil || p.metrics == nil {
		return
	}
	p.metrics.RecordLighthouseInspectBufferDepth(p.agent.config.Source, len(p.buffer))
}

// recordDrop reports discarded inspects only when this App participates in project Metrics.
func (p *InspectPublisher[R]) recordDrop(reason string, count int) {
	if p == nil || p.metrics == nil {
		return
	}
	p.metrics.RecordLighthouseInspectDropped(p.agent.config.Source, reason, count)
}

// recordFlush reports Lighthouse delivery outcomes only when this App participates in project Metrics.
func (p *InspectPublisher[R]) recordFlush(batchSize int, duration time.Duration, err error) {
	if p == nil || p.metrics == nil {
		return
	}
	p.metrics.RecordLighthouseInspectFlush(p.agent.config.Source, batchSize, duration, err)
}
