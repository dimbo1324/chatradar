package web

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandleHidesUnknownErrors(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
		body   string
	}{
		{nil, 200, `{"ok":true}`},
		{NotFound("нет"), 404, `{"code":"not_found","message":"нет"}`},
		{errors.New("password is 123"), 500, `{"code":"internal","message":"внутренняя ошибка"}`},
	} {
		w := httptest.NewRecorder()
		Handle(func(*http.Request) (any, error) { return OK, c.err })(w, httptest.NewRequest(http.MethodGet, "/", nil))
		if w.Code != c.status || w.Body.String() != c.body {
			t.Errorf("%v: got %d %s", c.err, w.Code, w.Body)
		}
	}
}

func TestAuth(t *testing.T) {
	handler := Auth("secret", Handle(func(*http.Request) (any, error) { return OK, nil }))
	for header, want := range map[string]int{"Bearer secret": 200, "Bearer other": 401, "secret": 401, "": 401} {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{}"))
		r.Header.Set("Authorization", header)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%q: got %d", header, w.Code)
		}
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Authorization", "Bearer ")
	Auth("", http.NotFoundHandler()).ServeHTTP(w, r)
	if w.Code != 401 {
		t.Error("an empty token opened the door")
	}
}
