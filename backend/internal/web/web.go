// Package web is the common part of the HTTP servers: JSON, errors and the token.
package web

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Error is an error the client may read.
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// BadRequest says what is wrong with a request.
func BadRequest(message string) error {
	return &Error{Status: http.StatusBadRequest, Code: "bad_request", Message: message}
}

// NotFound says that a thing does not exist.
func NotFound(message string) error {
	return &Error{Status: http.StatusNotFound, Code: "not_found", Message: message}
}

// Conflict says that a thing is in another state than the request needs.
func Conflict(message string) error {
	return &Error{Status: http.StatusConflict, Code: "conflict", Message: message}
}

// Confirm refuses a dangerous action that was not confirmed.
func Confirm(confirmed bool) error {
	if confirmed {
		return nil
	}
	return &Error{
		Status: http.StatusConflict, Code: "confirmation_required", Message: "действие нужно подтвердить: confirm = true",
	}
}

// Unavailable says that another service does not answer.
func Unavailable(message string) error {
	return &Error{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: message}
}

// OK is the answer when there is nothing else to say.
var OK = map[string]bool{"ok": true}

// Handle turns a function into a handler: its value or its error becomes the JSON of the response.
func Handle(fn func(r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		value, err := fn(r)
		if err == nil {
			Write(w, http.StatusOK, value)
			return
		}
		var known *Error
		if !errors.As(err, &known) {
			if r.Context().Err() == nil {
				slog.Error("request failed", "method", r.Method, "route", r.Pattern, "error", err)
			}
			known = &Error{Status: http.StatusInternalServerError, Code: "internal", Message: "внутренняя ошибка"}
		}
		Write(w, known.Status, known)
	}
}

// Write sends a value as JSON.
func Write(w http.ResponseWriter, status int, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		slog.Error("response not encoded", "error", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// Read decodes the body of a request. An empty body is an empty value.
func Read[T any](r *http.Request) (T, error) {
	var v T
	data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
	if err != nil {
		return v, BadRequest("тело запроса не прочитано")
	}
	if len(data) > 1<<20 {
		return v, &Error{Status: http.StatusRequestEntityTooLarge, Code: "too_large", Message: "тело запроса больше 1 МиБ"}
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return v, nil
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return v, BadRequest("тело запроса — не тот JSON, который ожидается")
	}
	return v, nil
}

// ID reads a number out of the path.
func ID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil {
		return 0, BadRequest(name + ": нужно число")
	}
	return id, nil
}

// Int reads a number out of the query.
func Int(r *http.Request, name string, def int) (int, error) {
	s := r.URL.Query().Get(name)
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, BadRequest(name + ": нужно число")
	}
	return n, nil
}

// Auth lets through only the requests with the token.
func Auth(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if token == "" || !ok || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			Write(w, http.StatusUnauthorized, &Error{Code: "unauthorized", Message: "нужен верный токен"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Actor returns who makes the request, for the audit log.
func Actor(r *http.Request) string {
	actor := r.Header.Get("X-Actor")
	if actor == "" || len(actor) > 64 {
		return "unknown"
	}
	return actor
}

// Health adds /healthz, the process is alive, and /readyz, it can work.
func Health(mux *http.ServeMux, ready func(ctx context.Context) error) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { Write(w, http.StatusOK, OK) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := ready(ctx); err != nil {
			Write(w, http.StatusServiceUnavailable, &Error{Code: "unavailable", Message: err.Error()})
			return
		}
		Write(w, http.StatusOK, OK)
	})
}
