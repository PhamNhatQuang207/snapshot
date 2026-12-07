package telemetry

import (
	"context"
	"io"
	"log/slog"

	"go.opentelemetry.io/otel/trace"
)

// NewLogger returns a logger that writes JSON lines to w and also passes every record to extra
// (Setup adds the OpenTelemetry handler, which ships logs to Loki).
//
// Lines logged with a context that holds a span (logger.InfoContext(ctx, ...)) get trace_id and
// span_id, so a log line can be matched with its trace.
func NewLogger(w io.Writer, extra ...slog.Handler) *slog.Logger {
	handlers := append([]slog.Handler{traceIDHandler{slog.NewJSONHandler(w, nil)}}, extra...)
	return slog.New(slog.NewMultiHandler(handlers...))
}

// traceIDHandler adds trace_id and span_id from the record's context.
type traceIDHandler struct{ slog.Handler }

func (h traceIDHandler) Handle(ctx context.Context, r slog.Record) error {
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		r = r.Clone()
		r.AddAttrs(slog.String("trace_id", sc.TraceID().String()), slog.String("span_id", sc.SpanID().String()))
	}
	return h.Handler.Handle(ctx, r)
}

func (h traceIDHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return traceIDHandler{h.Handler.WithAttrs(attrs)}
}

func (h traceIDHandler) WithGroup(name string) slog.Handler {
	return traceIDHandler{h.Handler.WithGroup(name)}
}
