package text

import (
	"slices"
	"strings"
	"testing"
)

func TestLang(t *testing.T) {
	for in, want := range map[string]string{
		"Какой банк открывает счёт без ВНЖ?":           "ru",
		"Which bank opens an account for a foreigner?": "en",
		"¿Qué banco abre una cuenta sin residencia?":   "es",
		"Купил iPhone":        "ru",
		"12345 👍":             "",
		"BROU Itaú Santander": "es",
	} {
		if got := Lang(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestFingerprint(t *testing.T) {
	base := "The office on the main street now accepts applications only by appointment and the queue is about three " +
		"weeks long, so book a slot in advance and bring the originals of every document with two copies of each"
	hash, sim := Fingerprint(base)

	copied, _ := Fingerprint(strings.ToUpper(base) + " https://example.com/1 2026!")
	if copied != hash {
		t.Error("case, links and numbers must not change the hash")
	}
	otherHash, near := Fingerprint(base + " please")
	if otherHash == hash {
		t.Error("another text has the same hash")
	}
	_, far := Fingerprint("A completely different note about renting a small flat near the beach for the whole summer")
	if Distance(sim, near) >= Distance(sim, far) {
		t.Errorf("near %d, far %d", Distance(sim, near), Distance(sim, far))
	}
	if h, s := Fingerprint("thanks a lot"); h != 0 || s != 0 {
		t.Error("a short text got a fingerprint")
	}
}

func TestLinks(t *testing.T) {
	got := Links(
		"See https://www.Example.com/a?utm_source=x&id=1#top, and (https://example.org/b). Join https://t.me/+secret",
		[]string{"https://example.org/b", "http://localhost/x", "ftp://example.org/c", "https://u:p@example.org/"},
	)
	var urls []string
	for _, l := range got {
		urls = append(urls, l.URL)
	}
	if !slices.Equal(urls, []string{"https://www.example.com/a?id=1", "https://example.org/b"}) {
		t.Errorf("got %v", urls)
	}
	if got[0].Domain != "example.com" || len(got[0].Hash) != 32 {
		t.Errorf("got %+v", got[0])
	}
}

func TestTerms(t *testing.T) {
	got := Terms("Сколько стоит перевод документов у нотариуса?")
	for _, want := range []string{"перевод", "перевод документов", "нотариуса"} {
		if !slices.Contains(got, want) {
			t.Errorf("%q is missing in %v", want, got)
		}
	}
	if slices.Contains(got, "у") || slices.Contains(got, "документов нотариуса") {
		t.Errorf("got %v", got)
	}
}

func TestCut(t *testing.T) {
	if got := Cut("short", 10); got != "short" {
		t.Errorf("got %q", got)
	}
	if got := Cut("один два три четыре", 13); got != "один два три…" {
		t.Errorf("got %q", got)
	}
}
