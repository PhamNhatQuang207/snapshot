package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestLoggerAddsTraceIDs(t *testing.T) {
	useTestProviders(t)
	ctx, span := Tracer().Start(context.Background(), "op")
	defer span.End()

	var buf bytes.Buffer
	logger := NewLogger(&buf)
	logger.InfoContext(ctx, "inside")
	logger.InfoContext(context.Background(), "outside")

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d log lines, want 2: %q", len(lines), buf.String())
	}
	var inside, outside map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &inside); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(lines[1]), &outside); err != nil {
		t.Fatal(err)
	}
	if inside["trace_id"] != span.SpanContext().TraceID().String() {
		t.Errorf("trace_id = %v, want %s", inside["trace_id"], span.SpanContext().TraceID())
	}
	if inside["span_id"] != span.SpanContext().SpanID().String() {
		t.Errorf("span_id = %v, want %s", inside["span_id"], span.SpanContext().SpanID())
	}
	if _, ok := outside["trace_id"]; ok {
		t.Errorf("line without a span has trace_id: %v", outside)
	}
	if _, ok := outside["span_id"]; ok {
		t.Errorf("line without a span has span_id: %v", outside)
	}
}

func TestLoggerKeepsAttrs(t *testing.T) {
	useTestProviders(t)
	ctx, span := Tracer().Start(context.Background(), "op")
	defer span.End()

	var buf bytes.Buffer
	NewLogger(&buf).With("svc", "x").InfoContext(ctx, "m", "k", "v")

	var line map[string]any
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatal(err)
	}
	if line["svc"] != "x" {
		t.Errorf("svc = %v, want x", line["svc"])
	}
	if line["k"] != "v" {
		t.Errorf("k = %v, want v", line["k"])
	}
	if line["trace_id"] != span.SpanContext().TraceID().String() {
		t.Errorf("trace_id = %v, want %s", line["trace_id"], span.SpanContext().TraceID())
	}
}
