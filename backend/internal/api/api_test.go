package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/dimbo1324/chatradar/backend/internal/backup"
	"github.com/dimbo1324/chatradar/backend/internal/digest"
	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/schedule"
	"github.com/dimbo1324/chatradar/backend/internal/settings"
)

// fake is a server without a database: only the requests that never reach it may be tried.
type fake struct {
	*Server
	mux     *http.ServeMux
	journal []auditEntry
	asked   map[string]string // The commands of the collector with their arguments.
	reply   event.CommandReply
	broken  error
}

func newFake() *fake {
	f := &fake{mux: http.NewServeMux(), asked: map[string]string{}, reply: event.CommandReply{OK: true}}
	log := slog.New(slog.DiscardHandler)
	f.Server = &Server{
		source: "control-api", loc: time.UTC, log: log, jobs: &schedule.Runner{Loc: time.UTC, Log: log},
		audit: func(_ context.Context, e auditEntry) { f.journal = append(f.journal, e) },
		request: func(_ context.Context, subject string, req, reply any, _ time.Duration) error {
			data, err := json.Marshal(req)
			if err != nil {
				return err
			}
			f.asked[strings.TrimPrefix(subject, event.CollectorPrefix)] = string(data)
			if f.broken != nil {
				return f.broken
			}
			*reply.(*event.CommandReply) = f.reply
			return nil
		},
	}
	f.backups = &backup.Maker{} // Backups are off.
	f.Routes(f.mux)
	return f
}

func (f *fake) do(method, path, actor, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-Actor", actor)
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	return w
}

func TestRefusals(t *testing.T) {
	for _, c := range []struct {
		method, path, body string
		status             int
	}{
		{"DELETE", "/v1/chats/1", `{"purge": true}`, 409},
		{"POST", "/v1/telegram/logout", `{}`, 409},
		{"DELETE", "/v1/chats/one", `{"confirm": true}`, 400},
		{"POST", "/v1/chats", `{"ref": "два слова"}`, 400},
		{"POST", "/v1/chats", `{"ref": "@example_group", "lang_hint": "russian"}`, 400},
		{"POST", "/v1/chats/1/recheck", `{"days": -1}`, 400},
		{"POST", "/v1/digests", `{"period": "когда-нибудь"}`, 400},
		{"POST", "/v1/digests", `{"target": "https://t.me/+AbCdEfGh12345"}`, 400},
		{"GET", "/v1/digests?status=lost", ``, 400},
		{"POST", "/v1/digests/1/feedback", `{"item": 1, "verdict": 5}`, 400},
		{"PUT", "/v1/digests/1/content", `{"items": [{"title": "a", "text": ""}]}`, 400},
		{"PATCH", "/v1/jobs/digest", `{"cron": "0 0 30 2 *"}`, 400},
		{"POST", "/v1/jobs/unknown/run", ``, 404},
		{"POST", "/v1/jobs/backup/run", ``, 409},
		{"GET", "/v1/backups", ``, 409},
		{"PUT", "/v1/interests/banks", `{}`, 400},
		{"POST", "/v1/interests/banks/examples", `{"text": " "}`, 400},
		{"PATCH", "/v1/settings", `{"digest_target": "не канал"}`, 400},
		{"GET", "/v1/hot?limit=100", ``, 400},
		{"POST", "/v1/audit", `{"action": "Some words"}`, 400},
		{"POST", "/v1/audit", `{"action": "stranger", "params": {"text": "a long text"}}`, 400},
	} {
		if w := newFake().do(c.method, c.path, "tg:1", c.body); w.Code != c.status {
			t.Errorf("%s %s %s: got %d %s", c.method, c.path, c.body, w.Code, w.Body)
		}
	}
}

func TestLogin(t *testing.T) {
	f := newFake()
	f.reply.Data = json.RawMessage(`{"step": "password_needed", "problem": "", "wait_seconds": 0}`)

	w := f.do("POST", "/v1/telegram/login/start", "tg:1", `{"phone": "+598 (99) 000-000"}`)
	if w.Code != 200 || f.asked["login.start"] != `{"phone":"+59899000000"}` {
		t.Errorf("start: %d, asked %s", w.Code, f.asked["login.start"])
	}
	w = f.do("POST", "/v1/telegram/login/code", "tg:1", `{"code": "1 2-3.4_5"}`)
	if want := `{"step":"password_needed","problem":"","wait_seconds":0}`; w.Body.String() != want {
		t.Errorf("code: got %s", w.Body)
	}
	if f.asked["login.code"] != `{"code":"12345"}` {
		t.Errorf("code: asked %s", f.asked["login.code"])
	}
	if w = f.do("POST", "/v1/telegram/login/password", "tg:1", `{"password": "example"}`); w.Code != 403 {
		t.Errorf("the bot sent a password: %d", w.Code)
	}
	if _, ok := f.asked["login.password"]; ok {
		t.Error("the password of the bot went further")
	}
	if w = f.do("POST", "/v1/telegram/login/password", "cli", `{"password": "example"}`); w.Code != 200 {
		t.Errorf("password: %d", w.Code)
	}
	if len(f.journal) != 4 || f.journal[2].Result != "forbidden" || f.journal[3].Actor != "cli" {
		t.Errorf("journal: %+v", f.journal)
	}
	for _, e := range f.journal {
		if len(e.Params) != 0 {
			t.Errorf("%s: secrets in the journal", e.Action)
		}
	}
}

func TestCommandFailures(t *testing.T) {
	f := newFake()
	f.broken = errors.New("no responders")
	if w := f.do("POST", "/v1/collector/pause", "cli", ""); w.Code != 503 {
		t.Errorf("no collector: %d", w.Code)
	}
	f.broken, f.reply = nil, event.CommandReply{Error: "signed_out"}
	if w := f.do("GET", "/v1/telegram/dialogs", "cli", ""); w.Code != 409 {
		t.Errorf("signed out: %d", w.Code)
	}
	f.reply = event.CommandReply{OK: true, Data: json.RawMessage("null")}
	if w := f.do("POST", "/v1/collector/resume", "cli", ""); w.Code != 200 || w.Body.String() != `{"ok":true}` {
		t.Errorf("resume: %d %s", w.Code, w.Body)
	}
}

func TestBackups(t *testing.T) {
	dir := t.TempDir()
	f := newFake()
	f.backups = backup.New(dir, 14, &pgconn.Config{}, nil, f.log)
	if w := f.do("GET", "/v1/backups", "cli", ""); w.Code != 200 || w.Body.String() != "[]" {
		t.Errorf("no backups yet: %d %s", w.Code, w.Body)
	}
	if err := os.WriteFile(filepath.Join(dir, "chatradar-20261222-060000.dump"), []byte("dump"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := `[{"name":"chatradar-20261222-060000.dump","size":4,"created_at":"2026-12-22T06:00:00Z"}]`
	if w := f.do("GET", "/v1/backups", "cli", ""); w.Code != 200 || w.Body.String() != want {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	f.backups = backup.New(filepath.Join(dir, "lost"), 14, &pgconn.Config{}, nil, f.log)
	if w := f.do("GET", "/v1/backups", "cli", ""); w.Code != 503 {
		t.Errorf("no folder: %d %s", w.Code, w.Body)
	}
}

func TestCheckSettings(t *testing.T) {
	manual := settings.Settings{DigestMode: settings.Manual, DigestTarget: "@first_channel"}
	auto := settings.Settings{DigestMode: settings.Auto, DigestTarget: "@first_channel"}
	other := settings.Settings{DigestMode: settings.Auto, DigestTarget: "@second_channel"}
	for i, c := range []struct {
		old, set  settings.Settings
		confirmed bool
		allowed   bool
	}{
		{auto, manual, false, true},
		{manual, auto, false, false},
		{manual, auto, true, true},
		{auto, auto, false, true},
		{auto, other, false, false},
		{manual, settings.Settings{DigestMode: settings.Auto}, true, false},
	} {
		if err := checkSettings(c.old, c.set, c.confirmed); (err == nil) != c.allowed {
			t.Errorf("case %d: %v", i, err)
		}
	}
}

func TestCheckItemsFillsLinks(t *testing.T) {
	items := []digest.Item{{Title: "a", Text: "b"}}
	if err := checkItems(items); err != nil || items[0].Links == nil {
		t.Errorf("got %v, %v", items, err)
	}
	items[0].Links = []digest.Link{{URL: "javascript:alert(1)"}}
	if checkItems(items) == nil {
		t.Error("a dangerous link was accepted")
	}
}

func TestExplain(t *testing.T) {
	for err, want := range map[error]string{
		nil: "ok", digest.ErrStatus: "conflict", digest.ErrNoItem: "not_found", schedule.ErrNotFound: "not_found",
		errors.New("the database is down"): "internal",
	} {
		if got := result(explain(err)); got != want {
			t.Errorf("%v: got %s, want %s", err, got, want)
		}
	}
}
