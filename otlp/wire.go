package otlp

import (
	"math"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/protobuf/encoding/protowire"
)

// message appends OTLP protobuf fields without linking generated Collector services.
type message []byte

// begin reserves a length prefix so nested messages share the batch buffer.
func (m *message) begin(field protowire.Number) int {
	*m = protowire.AppendTag(*m, field, protowire.BytesType)
	*m = append(*m, 0)
	return len(*m)
}

// end expands the one-byte prefix only for payloads larger than 127 bytes.
func (m *message) end(start int) {
	n := uint64(len(*m) - start)
	if extra := protowire.SizeVarint(n) - 1; extra > 0 {
		*m = append(*m, make([]byte, extra)...)
		copy((*m)[start+extra:], (*m)[start:start+int(n)])
	}
	protowire.AppendVarint((*m)[:start-1], n)
}

// bytes preserves zero-length oneof values.
func (m *message) bytes(field protowire.Number, b []byte) {
	*m = protowire.AppendBytes(protowire.AppendTag(*m, field, protowire.BytesType), b)
}

// text replaces invalid UTF-8 so one malformed attribute cannot poison a batch.
func (m *message) text(field protowire.Number, s string) {
	*m = protowire.AppendString(protowire.AppendTag(*m, field, protowire.BytesType), strings.ToValidUTF8(s, "�"))
}

// number preserves explicit zeroes in AnyValue.
func (m *message) number(field protowire.Number, v uint64) {
	*m = protowire.AppendVarint(protowire.AppendTag(*m, field, protowire.VarintType), v)
}

// flags uses the fixed-width fields required by the trace and log schemas.
func (m *message) flags(field protowire.Number, v uint32) {
	*m = protowire.AppendFixed32(protowire.AppendTag(*m, field, protowire.Fixed32Type), v)
}

// timestamp omits absent and pre-epoch times instead of wrapping to a future date.
func (m *message) timestamp(field protowire.Number, t time.Time) {
	if !t.IsZero() && t.UnixNano() > 0 {
		*m = protowire.AppendFixed64(protowire.AppendTag(*m, field, protowire.Fixed64Type), uint64(t.UnixNano()))
	}
}

// attributes emits repeated KeyValue messages from common.proto.
func (m *message) attributes(field protowire.Number, pairs []attribute.KeyValue) {
	for _, kv := range pairs {
		m.pair(field, kv)
	}
}

// pair keeps the same AnyValue mapping for resources, spans and logs.
func (m *message) pair(field protowire.Number, kv attribute.KeyValue) {
	p := m.begin(field)
	m.text(1, string(kv.Key))
	m.value(2, kv.Value)
	m.end(p)
}

// value maps SDK values to the AnyValue oneof, including heterogeneous arrays.
func (m *message) value(field protowire.Number, v attribute.Value) {
	p := m.begin(field)
	switch v.Type() {
	case attribute.STRING:
		m.text(1, v.AsString())
	case attribute.BOOL:
		if v.AsBool() {
			m.number(2, 1)
		} else {
			m.number(2, 0)
		}
	case attribute.INT64:
		m.number(3, uint64(v.AsInt64()))
	case attribute.FLOAT64:
		*m = protowire.AppendFixed64(protowire.AppendTag(*m, 4, protowire.Fixed64Type), math.Float64bits(v.AsFloat64()))
	case attribute.BYTESLICE:
		m.bytes(7, v.AsByteSlice())
	case attribute.MAP:
		a := m.begin(6)
		m.attributes(1, v.AsMap())
		m.end(a)
	case attribute.SLICE, attribute.BOOLSLICE, attribute.STRINGSLICE, attribute.INT64SLICE, attribute.FLOAT64SLICE:
		a := m.begin(5)
		switch v.Type() {
		case attribute.SLICE:
			for _, x := range v.AsSlice() {
				m.value(1, x)
			}
		case attribute.BOOLSLICE:
			for _, x := range v.AsBoolSlice() {
				m.value(1, attribute.BoolValue(x))
			}
		case attribute.STRINGSLICE:
			for _, x := range v.AsStringSlice() {
				m.value(1, attribute.StringValue(x))
			}
		case attribute.INT64SLICE:
			for _, x := range v.AsInt64Slice() {
				m.value(1, attribute.Int64Value(x))
			}
		case attribute.FLOAT64SLICE:
			for _, x := range v.AsFloat64Slice() {
				m.value(1, attribute.Float64Value(x))
			}
		}
		m.end(a)
	}
	m.end(p)
}
