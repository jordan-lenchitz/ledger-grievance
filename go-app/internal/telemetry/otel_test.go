package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
)

func TestSetupOTEL(t *testing.T) {
	ctx := t.Context()
	shutdown, err := SetupOTEL(ctx)
	require.NoError(t, err)
	require.NotNil(t, shutdown)
	require.NoError(t, shutdown(ctx))
}

func TestRequestIDFromContext_Nil(t *testing.T) {
	var nilCtx = context.Context(nil)
	assert.Equal(t, "", RequestIDFromContext(nilCtx))
}

func TestContextHandler_AttachesRequestIDAndSpanAndWrapsAttrsGroup(t *testing.T) {
	var buf bytes.Buffer
	base := NewContextHandler(slog.NewJSONHandler(&buf, nil))
	logger := slog.New(base.WithAttrs([]slog.Attr{slog.String("service", "ledger")}).WithGroup("meta"))

	traceID, err := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	require.NoError(t, err)
	spanID, err := trace.SpanIDFromHex("00f067aa0ba902b7")
	require.NoError(t, err)
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    traceID,
		SpanID:     spanID,
		TraceFlags: trace.FlagsSampled,
	})

	ctx := trace.ContextWithSpanContext(WithRequestID(t.Context(), "req-abc-123"), sc)
	logger.InfoContext(ctx, "hello", "k", "v")

	var entry map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
	assert.Equal(t, "ledger", entry["service"])
	assert.Equal(t, "hello", entry["msg"])
	meta, ok := entry["meta"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "req-abc-123", meta["request_id"])
	assert.Equal(t, traceID.String(), meta["trace_id"])
	assert.Equal(t, spanID.String(), meta["span_id"])
}
