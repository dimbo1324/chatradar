package archive

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestParse(t *testing.T) {
	r, err := Parse([]byte(`{"v":1,"kind":"message","source":"telegram","chat_id":-1001234567890,"msg_id":4821,` +
		`"date":"2026-11-30T15:04:05Z","edit_date":null,"fetched_at":"2026-11-30T15:04:09Z","sender_id":555000111,` +
		`"sender_name":null,"sender_username":null,"text":"Does any bank open an account?","reply_to_msg_id":4810,` +
		`"topic_id":null,"grouped_id":null,"forwarded":false,"service":null,"link":"https://t.me/c/1234567890/4821",` +
		`"media":{"type":"voice","mime":"audio/ogg","size":1000,"duration":7,"width":null,"height":null,` +
		`"file_name":null,"file":null},"views":10,"reactions":{"total":3,"top":[["👍",3]]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if r.MsgID != 4821 || *r.ReplyTo != 4810 || r.EditDate != nil || r.Media.Type != "voice" ||
		*r.Media.Duration != 7 || *r.Views != 10 || r.Forwards != nil || r.Reactions.Total != 3 {
		t.Errorf("got %+v", r)
	}

	if _, err := Parse([]byte(`{"v":1,"kind":"poll","msg_id":1}`)); !errors.Is(err, ErrUnknown) {
		t.Errorf("unknown kind: got %v", err)
	}
	if _, err := Parse([]byte(`{"v":2,"kind":"message","msg_id":1}`)); !errors.Is(err, ErrUnknown) {
		t.Errorf("unknown version: got %v", err)
	}
	if _, err := Parse([]byte(`{"v":1,`)); err == nil || errors.Is(err, ErrUnknown) {
		t.Errorf("cut line: got %v", err)
	}
}

func TestChatsReadsStatesAndDropsForeignParts(t *testing.T) {
	root := t.TempDir()
	write := func(dir, state string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, dir, "state.json"), []byte(state), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("example_-1001", `{"v":1,"chat_id":-1001,"title":"Example","username":null,"chunks":{
		"2026-11_002":{"bytes":2},"2026-11_001":{"bytes":1},"../x":{"bytes":3},"2026-13_001":{},"2026-12_000":{}}}`)
	write("broken_-1002", `{"v":1,`)
	write("_packs", `{"v":1,"chat_id":5}`)

	var bad []string
	chats, err := Chats(root, func(dir string, _ error) { bad = append(bad, dir) })
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 1 || !slices.Equal(chats[0].Parts(), []string{"2026-11_001", "2026-11_002"}) {
		t.Errorf("got %+v", chats)
	}
	if !slices.Equal(bad, []string{"broken_-1002"}) {
		t.Errorf("bad: %v", bad)
	}
}

func TestMediaPathStaysInsideTheChat(t *testing.T) {
	c := Chat{Dir: "example_-1001"}
	if got, ok := c.MediaPath("media/2026-11/5.jpg"); !ok || got != "example_-1001/media/2026-11/5.jpg" {
		t.Errorf("got %q %v", got, ok)
	}
	for _, file := range []string{"", "../other/1.jpg", "/etc/passwd"} {
		if got, ok := c.MediaPath(file); ok {
			t.Errorf("%q became %q", file, got)
		}
	}
}
