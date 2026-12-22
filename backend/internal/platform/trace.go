package platform

import (
	"context"

	"homedeck-server/backend/internal/contract"
)

// The names a trace id travels under.
const (
	TraceEventHeader = "Homedeck-Trace"
	TraceHTTPHeader  = "x-homedeck-trace"

	maxTraceLength = 64
)

type traceKey struct{}

// WithTrace puts a trace id on a context.
func WithTrace(ctx context.Context, trace string) context.Context {
	return context.WithValue(ctx, traceKey{}, trace)
}

// TraceFrom is the context's trace id, "" without one.
func TraceFrom(ctx context.Context) string {
	trace, _ := ctx.Value(traceKey{}).(string)

	return trace
}

// TraceOrNew is the context's trace id, or a fresh one.
func TraceOrNew(ctx context.Context) string {
	if trace := TraceFrom(ctx); trace != "" {
		return trace
	}

	return contract.NewEventID()
}

// AcceptTrace keeps a received id that is well formed and makes a new one otherwise.
func AcceptTrace(received string) string {
	if received == "" || len(received) > maxTraceLength {
		return contract.NewEventID()
	}
	for _, char := range []byte(received) {
		switch {
		case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z',
			char >= '0' && char <= '9', char == '-', char == '_':
		default:
			return contract.NewEventID()
		}
	}

	return received
}
