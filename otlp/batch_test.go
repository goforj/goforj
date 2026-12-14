package otlp

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	logs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	traces "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/proto"
)

// sampleSpan exercises remote links, dropped counts and both schema URLs.
func sampleSpan() tracetest.SpanStub {
	state, _ := trace.ParseTraceState("vendor=abc")
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}, TraceFlags: 1, TraceState: state})
	parent := sc.WithSpanID(trace.SpanID{3}).WithRemote(true)
	now := time.Unix(1770000000, 123)
	return tracetest.SpanStub{
		Name: "GET /test", SpanContext: sc, Parent: parent, StartTime: now, EndTime: now.Add(time.Second), SpanKind: trace.SpanKindServer,
		Status:            sdktrace.Status{Code: codes.Error, Description: "failed"},
		DroppedAttributes: 2, DroppedEvents: 3, DroppedLinks: 4,
		Events:               []sdktrace.Event{{Name: "read", Time: now, Attributes: []attribute.KeyValue{attribute.Bool("ok", false)}, DroppedAttributeCount: 5}},
		Links:                []sdktrace.Link{{SpanContext: parent, Attributes: []attribute.KeyValue{attribute.Int("count", -10)}, DroppedAttributeCount: 6}},
		Attributes:           []attribute.KeyValue{attribute.String("path", "/test")},
		Resource:             resource.NewWithAttributes("resource/v1", attribute.String("service.name", "ledger")),
		InstrumentationScope: instrumentation.Scope{Name: "db", Version: "1", SchemaURL: "scope/v1", Attributes: attribute.NewSet(attribute.Int("n", 1))},
	}
}

// TestTraceWireFormat verifies the hand-written encoder against the official Collector schema.
func TestTraceWireFormat(t *testing.T) {
	var b batch
	s := sampleSpan()
	b.span(s.Snapshot())
	s.Status = sdktrace.Status{Code: codes.Ok}
	b.span(s.Snapshot())
	s.InstrumentationScope.Name = "other"
	b.span(s.Snapshot())
	s.Resource = resource.Empty()
	b.span(s.Snapshot())
	var req traces.ExportTraceServiceRequest
	if err := proto.Unmarshal(b.finish(), &req); err != nil {
		t.Fatal(err)
	}
	if len(req.ResourceSpans) != 2 || len(req.ResourceSpans[0].ScopeSpans) != 2 {
		t.Fatal(&req)
	}
	r := req.ResourceSpans[0]
	scope := r.ScopeSpans[0]
	if r.SchemaUrl != "resource/v1" || r.Resource.Attributes[0].Value.GetStringValue() != "ledger" || scope.SchemaUrl != "scope/v1" || scope.Scope.Name != "db" || scope.Scope.Version != "1" || scope.Scope.Attributes[0].Value.GetIntValue() != 1 || len(scope.Spans) != 2 {
		t.Fatal(r)
	}
	v := scope.Spans[0]
	if v.TraceId[0] != 1 || v.SpanId[0] != 2 || v.ParentSpanId[0] != 3 || v.TraceState != "vendor=abc" || v.Flags != 0x301 || v.Name != s.Name || v.Kind != 2 || v.StartTimeUnixNano != uint64(s.StartTime.UnixNano()) || v.EndTimeUnixNano != uint64(s.EndTime.UnixNano()) || v.Status.Code != 2 || v.Status.Message != "failed" || scope.Spans[1].Status.Code != 1 {
		t.Fatal(v)
	}
	if v.DroppedAttributesCount != 2 || v.DroppedEventsCount != 3 || v.DroppedLinksCount != 4 || v.Events[0].DroppedAttributesCount != 5 || v.Links[0].DroppedAttributesCount != 6 || v.Links[0].Flags != 0x301 || v.Links[0].Attributes[0].Value.GetIntValue() != -10 || v.Events[0].Name != "read" || v.Attributes[0].Value.GetStringValue() != "/test" {
		t.Fatal(v)
	}
}

// TestLogWireFormat covers nested values, explicit zeroes and multi-byte length prefixes.
func TestLogWireFormat(t *testing.T) {
	var r log.Record
	now := time.Now()
	r.SetTimestamp(now)
	r.SetObservedTimestamp(now.Add(time.Second))
	r.SetTraceID(trace.TraceID{1})
	r.SetSpanID(trace.SpanID{2})
	r.SetTraceFlags(1)
	r.SetSeverity(9)
	r.SetSeverityText("Info")
	r.SetEventName("event")
	large := strings.Repeat("x", 17000)
	r.SetBody(attribute.MapValue(attribute.KeyValue{Key: "items", Value: attribute.SliceValue(attribute.ByteSliceValue([]byte{1, 2}), attribute.StringValue(large))},
		attribute.IntSlice("ints", []int{-1, 0}), attribute.Float64Slice("doubles", []float64{math.Inf(1)}), attribute.BoolSlice("bools", []bool{true, false}), attribute.StringSlice("strings", []string{"", "invalid\xff"})))
	var b batch
	b.record(&r)
	b.record(&log.Record{})
	var req logs.ExportLogsServiceRequest
	if err := proto.Unmarshal(b.finish(), &req); err != nil {
		t.Fatal(err)
	}
	records := req.ResourceLogs[0].ScopeLogs[0].LogRecords
	v := records[0]
	if v.TraceId[0] != 1 || v.SpanId[0] != 2 || v.Flags != 1 || v.TimeUnixNano != uint64(now.UnixNano()) || v.ObservedTimeUnixNano != uint64(now.Add(time.Second).UnixNano()) || v.EventName != "event" || v.SeverityNumber != 9 || v.SeverityText != "Info" || records[1].TimeUnixNano != 0 || records[1].TraceId != nil {
		t.Fatal("log metadata changed")
	}
	arrays := map[string]*common.ArrayValue{}
	for _, kv := range v.Body.GetKvlistValue().Values {
		arrays[kv.Key] = kv.Value.GetArrayValue()
	}
	items := arrays["items"].Values
	if !bytes.Equal(items[0].GetBytesValue(), []byte{1, 2}) || items[1].GetStringValue() != large {
		t.Fatal("lost nested body")
	}

	if arrays["ints"].Values[0].GetIntValue() != -1 || !math.IsInf(arrays["doubles"].Values[0].GetDoubleValue(), 1) || !arrays["bools"].Values[0].GetBoolValue() || arrays["bools"].Values[1].Value == nil || arrays["strings"].Values[0].Value == nil || arrays["strings"].Values[1].GetStringValue() != "invalid�" {
		t.Fatal("lost typed array elements")
	}
}

// BenchmarkTraceBatch measures encoding independently of HTTP and Collector latency.
func BenchmarkTraceBatch(b *testing.B) {
	s := sampleSpan().Snapshot()
	b.ReportAllocs()
	for b.Loop() {
		var batch batch
		for range 128 {
			batch.span(s)
		}
		batch.finish()
	}
}
