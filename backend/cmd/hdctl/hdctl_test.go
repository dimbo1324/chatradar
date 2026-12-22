package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for _, c := range []struct {
		in    []string
		words []string
		check func(o options) bool
	}{
		{[]string{"chats", "remove", "-1001234567890", "--purge"}, []string{"chats", "remove", "-1001234567890"},
			func(o options) bool { return o.purge && !o.yes }},
		{[]string{"search", "банк", "--period", "last week", "--chat", "-1001", "--chat=@x", "--json"},
			[]string{"search", "банк"},
			func(o options) bool { return o.period == "last week" && len(o.chats) == 2 && o.chats[0] == "-1001" }},
		{[]string{"--yes", "search", "--", "-кредит", "--json"}, []string{"search", "-кредит", "--json"},
			func(o options) bool { return o.yes && !o.json }},
		{[]string{"hot"}, []string{"hot"}, func(o options) bool { return o.limit == 10 }},
	} {
		words, o, _, err := parse(c.in)
		if err != nil || !slices.Equal(words, c.words) || !c.check(o) {
			t.Errorf("%q: got %q, %+v, %v", c.in, words, o, err)
		}
	}
	for _, in := range [][]string{{"hot", "--limit"}, {"hot", "--limit", "many"}, {"hot", "--nothing"}, {"-x"}} {
		if _, _, _, err := parse(in); err == nil {
			t.Errorf("%q was accepted", in)
		}
	}
}

func TestCommands(t *testing.T) {
	flags := newFlags(&options{})
	for _, cmd := range commands {
		for _, name := range cmd.flags {
			if flags.Lookup(name) == nil {
				t.Errorf("%s: no flag %s", cmd.name, name)
			}
		}
		if got, _, ok := find(strings.Fields(cmd.name)); !ok || got.name != cmd.name {
			t.Errorf("%s is not found", cmd.name)
		}
	}
	cmd, rest, ok := find([]string{"search", "status"})
	if !ok || cmd.name != "search" || len(rest) != 1 {
		t.Errorf("got %s %q", cmd.name, rest)
	}
	if cmd.check(rest, []string{"purge"}) == nil || cmd.check(nil, nil) == nil {
		t.Error("a wrong flag or a missing word was accepted")
	}
}

func TestAssignments(t *testing.T) {
	known := map[string]kind{"enabled": yesNo, "tags": words, "top": number, "lang": word}
	got, err := assignments([]string{"enabled=нет", "tags=banks, law,", "top=5", "lang="}, known)
	want := map[string]any{"enabled": false, "tags": []string{"banks", "law"}, "top": 5, "lang": ""}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, %v", got, err)
	}
	for _, pair := range []string{"enabled", "enabled=maybe", "top=many", "color=red"} {
		if _, err := assignments([]string{pair}, known); err == nil {
			t.Errorf("%q was accepted", pair)
		}
	}
}

func TestFindChat(t *testing.T) {
	id := int64(-1001234567890)
	all := []chat{
		{ID: 1, Ref: "@Example_Group", Title: "Пример"},
		{ID: 2, Ref: "-1001234567890", ChatID: &id, Username: "example_channel", Title: "Канал"},
		{ID: 3, Ref: "@first_twin", Title: "Близнец"},
		{ID: 4, Ref: "@second_twin", Title: "Близнец"},
	}
	for ref, want := range map[string]int64{
		"1": 1, "@example_group": 1, "example_group": 1, "https://t.me/example_group/": 1, "пример": 1,
		"-1001234567890": 2, "@example_channel": 2,
	} {
		if got, err := findChat(all, ref); err != nil || got.ID != want {
			t.Errorf("%q: got %d, %v", ref, got.ID, err)
		}
	}
	for _, ref := range []string{"Близнец", "@nobody", ""} {
		if _, err := findChat(all, ref); err == nil {
			t.Errorf("%q was found", ref)
		}
	}
}

func TestPrintable(t *testing.T) {
	if got := line("a\x1b[31m\tb\nc\u202e"); got != "a[31m b c" {
		t.Errorf("got %q", got)
	}
	if got := cut("абвгд", 3); got != "аб…" {
		t.Errorf("got %q", got)
	}
}

// serve starts a control-api that knows some answers and remembers the bodies of the requests.
func serve(t *testing.T, answers map[string]string) map[string][]string {
	t.Helper()
	asked := map[string][]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		route := r.Method + " " + r.URL.Path
		asked[route] = append(asked[route], string(body))
		answer, ok := answers[route]
		if !ok || r.Header.Get("Authorization") != "Bearer test" || r.Header.Get("X-Actor") != "cli" {
			w.WriteHeader(http.StatusNotFound)
			answer = `{"code": "not_found", "message": "нет такого"}`
		}
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(server.Close)
	t.Setenv("CHATRADAR_CONTROL_API_URL", server.URL)
	t.Setenv("CHATRADAR_AGENT_URL", server.URL)
	t.Setenv("CHATRADAR_INTERNAL_TOKEN", "test")
	return asked
}

func TestRemoveAsksFirst(t *testing.T) {
	const path = "DELETE /v1/chats/1"
	asked := serve(t, map[string]string{"GET /v1/chats": `[{"id": 1, "ref": "@example_group"}]`, path: `{"ok": true}`})
	args := []string{"chats", "remove", "@example_group"}

	if err := run(args, strings.NewReader("нет\n"), io.Discard, io.Discard); err == nil || len(asked[path]) != 0 {
		t.Errorf("removed without a yes: %v", err)
	}
	if err := run(args, strings.NewReader("да\n"), io.Discard, io.Discard); err != nil || len(asked[path]) != 1 {
		t.Errorf("not removed: %v", err)
	}
	err := run(append(args, "--yes"), strings.NewReader(""), io.Discard, io.Discard)
	if err != nil || len(asked[path]) != 2 {
		t.Errorf("not removed with --yes: %v", err)
	}
	var body struct{ Confirm, Purge bool }
	if err := json.Unmarshal([]byte(asked[path][0]), &body); err != nil || !body.Confirm || body.Purge {
		t.Errorf("sent %s", asked[path][0])
	}
}

func TestOutput(t *testing.T) {
	serve(t, map[string]string{"GET /v1/jobs": `[{"name": "digest", "cron": "0 10 * * 0", "enabled": true}]`})
	var out bytes.Buffer
	if err := run([]string{"jobs", "list"}, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "ЗАДАНИЕ") || !strings.Contains(out.String(), "0 10 * * 0") {
		t.Errorf("got %s", out.String())
	}
	out.Reset()
	if err := run([]string{"jobs", "list", "--json"}, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !json.Valid(out.Bytes()) {
		t.Errorf("not JSON: %s", out.String())
	}
	if err := run([]string{"jobs", "run", "nothing"}, strings.NewReader(""), &out, io.Discard); err == nil ||
		err.Error() != "нет такого" {
		t.Errorf("got %v", err)
	}
}

func TestBackups(t *testing.T) {
	const path = "POST /v1/jobs/backup/run"
	answers := map[string]string{
		path: `{"ok": true}`,
		"GET /v1/backups": `[{"name": "chatradar-20261222-060000.dump", "size": 1572864,
			"created_at": "2026-12-22T06:00:00Z"}]`,
	}
	asked := serve(t, answers)
	t.Setenv("CHATRADAR_TIMEZONE", "America/Montevideo")
	var out bytes.Buffer
	err := run([]string{"backup", "now"}, strings.NewReader(""), &out, io.Discard)
	if err != nil || len(asked[path]) != 1 {
		t.Errorf("not started: %v", err)
	}
	out.Reset()
	if err := run([]string{"backup", "list"}, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"chatradar-20261222-060000.dump", "1.5 МБ", "2026-12-22 03:00"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in %s", want, out.String())
		}
	}
}
