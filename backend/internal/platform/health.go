package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// ReadinessCheck is one thing a service needs.
type ReadinessCheck struct {
	Name  string
	Check func(context.Context) error
}

type checkResult struct {
	Name  string  `json:"name"`
	OK    bool    `json:"ok"`
	Error *string `json:"error"`
}

// HealthHandler serves /healthz and /readyz, which Compose and the monitor read.
func HealthHandler(mux *http.ServeMux, checks ...ReadinessCheck) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		results := make([]checkResult, 0, len(checks))
		ready := true
		for _, check := range checks {
			result := checkResult{Name: check.Name, OK: true}
			if err := check.Check(r.Context()); err != nil {
				text := err.Error()
				result.OK, result.Error, ready = false, &text, false
			}
			results = append(results, result)
		}
		w.Header().Set("Content-Type", "application/json")
		if !ready {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(struct {
			Ready  bool          `json:"ready"`
			Checks []checkResult `json:"checks"`
		}{ready, results})
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(status int) {
	s.status = status
	s.ResponseWriter.WriteHeader(status)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// LogRequests makes every request a logged process. The route's pattern is logged, never the
// path: a path can hold a chat's reference, a query a question. The health routes, asked every
// few seconds, are only traced.
func LogRequests(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		trace := AcceptTrace(r.Header.Get(TraceHTTPHeader))
		_, route := mux.Handler(r)
		if route == "" {
			route = "unmatched"
		}
		level := LevelInfo
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			level = LevelTrace
		}
		w.Header().Set(TraceHTTPHeader, trace)
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		_ = Process(WithTrace(r.Context(), trace), level, "http.request", func(ctx context.Context) error {
			mux.ServeHTTP(recorder, r.WithContext(ctx))
			Note(ctx, "status", recorder.status)
			if recorder.status >= http.StatusInternalServerError {
				return fmt.Errorf("HTTP %d", recorder.status)
			}

			return nil
		}, F("method", r.Method), F("route", route))
	})
}

// Serve listens until the context ends, then lets open requests finish.
func Serve(ctx context.Context, address string, mux *http.ServeMux) error {
	server := &http.Server{Addr: address, Handler: LogRequests(mux), ReadHeaderTimeout: 10 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	Info(ctx, "platform", "HTTP listening", F("addr", address))
	select {
	case err := <-done:
		return fmt.Errorf("serve %s: %w", address, err)
	case <-ctx.Done():
	}
	grace, cancel := context.WithTimeout(context.WithoutCancel(ctx), Grace)
	defer cancel()
	if err := server.Shutdown(grace); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("stop the HTTP server: %w", err)
	}

	return nil
}

// Heartbeat timing.
const (
	HeartbeatInterval = 30 * time.Second
	SleepGap          = 120 * time.Second
	DownAfter         = 180 * time.Second
)

// RunHeartbeat beats until the context ends.
func RunHeartbeat(ctx context.Context, service string, beat func(context.Context, string) error) {
	ticker := time.NewTicker(HeartbeatInterval)
	defer ticker.Stop()
	for {
		if err := beat(ctx, service); err != nil && ctx.Err() == nil {
			Warn(ctx, "platform", "heartbeat failed", F("error", err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
