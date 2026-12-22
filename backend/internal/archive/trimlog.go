// `_trim_log.jsonl`. Unlike the archive's parts, its lines have a space after `,` and `:`.

package archive

import (
	"fmt"
	"strconv"
	"strings"
)

// TrimLogEntry is one line of the trim log.
type TrimLogEntry struct {
	When    UTCSeconds
	Kind    string
	ChatID  int64
	Percent *uint8
	Parts   []string
	Records uint64
	Bytes   uint64
	Reason  string
}

func quoted(text string) string { return string(appendString(nil, text)) }

// Line is the entry as written.
func (e TrimLogEntry) Line() string {
	parts := make([]string, len(e.Parts))
	for i, part := range e.Parts {
		parts[i] = quoted(part)
	}
	percent := "null"
	if e.Percent != nil {
		percent = strconv.Itoa(int(*e.Percent))
	}

	return fmt.Sprintf(`{"when": %s, "kind": %s, "chat_id": %d, "pct": %s, "parts": [%s], "records": %d, "bytes": %d, "reason": %s}`+"\n",
		quoted(e.When.String()), quoted(e.Kind), e.ChatID, percent, strings.Join(parts, ", "),
		e.Records, e.Bytes, quoted(e.Reason))
}

func appendTrimLog(root string, entry TrimLogEntry) error {
	return AppendLine(TrimLogPath(root), []byte(entry.Line()))
}
