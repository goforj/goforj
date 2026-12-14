package otlp

import (
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// batch coalesces consecutive records without reordering interleaved scopes.
// Both Export requests share the resource and instrumentation envelope.
type batch struct {
	message
	resource                  *resource.Resource
	scope                     instrumentation.Scope
	resourceStart, scopeStart int
}

// sameScope compares attribute contents even when two sets use different backing storage.
func sameScope(a, b instrumentation.Scope) bool {
	return a.Name == b.Name && a.Version == b.Version && a.SchemaURL == b.SchemaURL && a.Attributes.Equals(&b.Attributes)
}

// group opens a new envelope only when the producer changes.
func (b *batch) group(r *resource.Resource, s instrumentation.Scope) {
	if b.scopeStart != 0 && r == b.resource && sameScope(s, b.scope) {
		return
	}
	if b.scopeStart != 0 {
		b.end(b.scopeStart)
	}
	if b.resourceStart == 0 || r != b.resource {
		if b.resourceStart != 0 {
			b.end(b.resourceStart)
		}
		b.resource = r
		b.resourceStart = b.begin(1)
		p := b.begin(1)
		if r != nil {
			b.attributes(1, r.Attributes())
		}
		b.end(p)
		if r != nil && r.SchemaURL() != "" {
			b.text(3, r.SchemaURL())
		}
	}
	b.scope = s
	b.scopeStart = b.begin(2)
	p := b.begin(1)
	b.text(1, s.Name)
	if s.Version != "" {
		b.text(2, s.Version)
	}
	b.attributes(3, s.Attributes.ToSlice())
	b.end(p)
	if s.SchemaURL != "" {
		b.text(3, s.SchemaURL)
	}
}

// finish closes the innermost scope before computing its resource length.
func (b *batch) finish() []byte {
	if b.scopeStart != 0 {
		b.end(b.scopeStart)
		b.end(b.resourceStart)
	}
	return b.message
}

// spanFlags distinguishes a known local parent from an unknown remote bit.
func spanFlags(flags trace.TraceFlags, parent trace.SpanContext) uint32 {
	v := uint32(flags) | 0x100
	if parent.IsRemote() {
		v |= 0x200
	}
	return v
}

// identity writes the common prefix of Span and Span.Link.
func (m *message) identity(sc trace.SpanContext) {
	tid, sid := sc.TraceID(), sc.SpanID()
	m.bytes(1, tid[:])
	m.bytes(2, sid[:])
	if state := sc.TraceState().String(); state != "" {
		m.text(3, state)
	}
}

// span follows opentelemetry/proto/trace/v1/trace.proto.
func (b *batch) span(s sdktrace.ReadOnlySpan) {
	b.group(s.Resource(), s.InstrumentationScope())
	p := b.begin(2)
	sc, parent := s.SpanContext(), s.Parent()
	b.identity(sc)
	if id := parent.SpanID(); id.IsValid() {
		b.bytes(4, id[:])
	}
	b.text(5, s.Name())
	b.number(6, uint64(s.SpanKind()))
	b.timestamp(7, s.StartTime())
	b.timestamp(8, s.EndTime())
	b.attributes(9, s.Attributes())
	b.number(10, uint64(s.DroppedAttributes()))
	for _, e := range s.Events() {
		q := b.begin(11)
		b.timestamp(1, e.Time)
		b.text(2, e.Name)
		b.attributes(3, e.Attributes)
		b.number(4, uint64(e.DroppedAttributeCount))
		b.end(q)
	}
	b.number(12, uint64(s.DroppedEvents()))
	for _, l := range s.Links() {
		q := b.begin(13)
		b.identity(l.SpanContext)
		b.attributes(4, l.Attributes)
		b.number(5, uint64(l.DroppedAttributeCount))
		b.flags(6, spanFlags(l.SpanContext.TraceFlags(), l.SpanContext))
		b.end(q)
	}
	b.number(14, uint64(s.DroppedLinks()))
	q := b.begin(15)
	status := s.Status()
	if status.Description != "" {
		b.text(2, status.Description)
	}
	// The Go SDK numbers Error before Ok, unlike OTLP.
	switch status.Code {
	case codes.Ok:
		b.number(3, 1)
	case codes.Error:
		b.number(3, 2)
	}
	b.end(q)
	b.flags(16, spanFlags(sc.TraceFlags(), parent))
	b.end(p)
}

// record follows opentelemetry/proto/logs/v1/logs.proto.
func (b *batch) record(r *log.Record) {
	b.group(r.Resource(), r.InstrumentationScope())
	p := b.begin(2)
	b.timestamp(1, r.Timestamp())
	b.number(2, uint64(r.Severity()))
	if s := r.SeverityText(); s != "" {
		b.text(3, s)
	}
	b.value(5, r.Body())
	r.WalkAttributes(func(kv attribute.KeyValue) bool { b.pair(6, kv); return true })
	b.number(7, uint64(r.DroppedAttributes()))
	b.flags(8, uint32(r.TraceFlags()))
	if id := r.TraceID(); id.IsValid() {
		b.bytes(9, id[:])
	}
	if id := r.SpanID(); id.IsValid() {
		b.bytes(10, id[:])
	}
	b.timestamp(11, r.ObservedTimestamp())
	if s := r.EventName(); s != "" {
		b.text(12, s)
	}
	b.end(p)
}
