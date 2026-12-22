package chats

import "testing"

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"@example_group":                    "@example_group",
		"example_group":                     "@example_group",
		"https://t.me/example_group":        "@example_group",
		"t.me/example_group/123":            "@example_group",
		"https://t.me/s/example_group":      "@example_group",
		"https://t.me/+AbCdEfGh12345":       "https://t.me/+AbCdEfGh12345",
		"https://t.me/joinchat/AbCdEfGh123": "https://t.me/+AbCdEfGh123",
		"https://t.me/c/1234567890/55":      "-1001234567890",
		"-1001234567890":                    "-1001234567890",
	} {
		got, err := Normalize(in)
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "@", "два слова", "https://example.org/x y", "123"} {
		if got, err := Normalize(in); err == nil {
			t.Errorf("%q became %q", in, got)
		}
	}
}
