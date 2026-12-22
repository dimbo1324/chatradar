package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"
)

// show prints the last answer: as it came with --json, by render without it.
func (c *cli) show(render func()) error {
	if !c.json {
		render()
		return nil
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, c.raw, "", "  "); err != nil {
		return err
	}
	pretty.WriteByte('\n')
	_, err := pretty.WriteTo(c.out)
	return err
}

// done is show for an action that has nothing to tell but its success.
func (c *cli) done(text string) error {
	return c.show(func() { c.println(text) })
}

func (c *cli) println(text string) { _, _ = fmt.Fprintln(c.out, text) }

func (c *cli) table(header []string, rows [][]string, empty string) {
	if len(rows) == 0 {
		c.println(empty)
		return
	}
	table(c.out, header, rows)
}

func table(w io.Writer, header []string, rows [][]string) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if header != nil {
		_, _ = fmt.Fprintln(tw, strings.Join(header, "\t"))
	}
	for _, row := range rows {
		_, _ = fmt.Fprintln(tw, strings.Join(row, "\t"))
	}
	_ = tw.Flush()
}

// line makes one line without control characters: names and texts are written by strangers, and a terminal obeys them.
func line(s string) string {
	return strings.Join(strings.Fields(printable(s)), " ")
}

// printable keeps the lines of a text and removes the other control characters.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case r == '\t':
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) && r != '\u200d': // The joiner of emoji is harmless.
			return -1
		}
		return r
	}, s)
}

func cut(s string, n int) string {
	runes := []rune(line(s))
	if len(runes) <= n {
		return string(runes)
	}
	return string(runes[:n-1]) + "…"
}

func (c *cli) time(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "—"
	}
	return t.In(c.loc).Format("2006-01-02 15:04")
}

func yes(b bool) string {
	if b {
		return "да"
	}
	return "нет"
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}
