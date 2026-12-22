// A digest as text: Markdown for the copy in `exports/digests/` and the owner's preview,
// Telegram HTML parts for the channel (at most 4096 characters each, split between items), and
// Telegraph nodes for the full version of a long digest (spec §6.11.8).
//
// Rendering is deterministic from the stored items, so removing an item or editing a text
// re-renders without calling a model.

package render

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"homedeck-server/backend/internal/contract"
)

// TelegramLimit is the most characters of one Bot API message.
const TelegramLimit = 4096

// Rubrics are the rubrics in their order (spec §6.11.5). Items with another rubric follow them.
func Rubrics() []string {
	return []string{"Главное", "Банки и деньги", "Документы", "Ваши чаты"}
}

// VisibleItems are the items that are shown: not removed, grouped by rubric in the order of
// Rubrics, then by their number.
func VisibleItems(items []contract.DigestItemView) []contract.DigestItemView {
	visible := make([]contract.DigestItemView, 0, len(items))
	for _, item := range items {
		if !item.Removed {
			visible = append(visible, item)
		}
	}
	rubrics := Rubrics()
	rank := func(rubric string) int {
		if index := slices.Index(rubrics, rubric); index >= 0 {
			return index
		}

		return len(rubrics)
	}
	slices.SortStableFunc(visible, func(a, b contract.DigestItemView) int {
		return cmp.Or(cmp.Compare(rank(a.Rubric), rank(b.Rubric)), cmp.Compare(a.No, b.No))
	})

	return visible
}

// Markdown writes the digest as Markdown.
func Markdown(title, periodLabel string, items []contract.DigestItemView) string {
	var out strings.Builder
	fmt.Fprintf(&out, "# %s\n\n_%s_\n", title, periodLabel)
	var rubric *string
	for _, item := range VisibleItems(items) {
		if rubric == nil || *rubric != item.Rubric {
			fmt.Fprintf(&out, "\n## %s\n", item.Rubric)
			rubric = &item.Rubric
		}
		fmt.Fprintf(&out, "\n**%d. %s**\n\n%s\n", item.No, item.Title, item.Body)
		for _, link := range item.Links {
			fmt.Fprintf(&out, "- %s\n", link)
		}
	}

	return out.String()
}

// TelegramHTMLParts writes the digest as Bot API HTML (`parse_mode = HTML`), split into parts of
// at most TelegramLimit characters. An item is never split unless it alone exceeds the limit.
func TelegramHTMLParts(title, periodLabel string, items []contract.DigestItemView) []string {
	header := fmt.Sprintf("<b>%s</b>\n<i>%s</i>\n", escapeHTML(title), escapeHTML(periodLabel))
	var blocks []string
	var rubric *string
	for _, item := range VisibleItems(items) {
		var block strings.Builder
		if rubric == nil || *rubric != item.Rubric {
			fmt.Fprintf(&block, "\n<b>%s</b>\n", escapeHTML(item.Rubric))
			rubric = &item.Rubric
		}
		fmt.Fprintf(&block, "\n<b>%d. %s</b>\n%s\n",
			item.No, escapeHTML(item.Title), escapeHTML(item.Body))
		links := make([]string, len(item.Links))
		for index, link := range item.Links {
			links[index] = fmt.Sprintf("<a href=\"%s\">[%d]</a>", escapeAttribute(link), index+1)
		}
		if len(links) > 0 {
			block.WriteString(strings.Join(links, " "))
			block.WriteByte('\n')
		}
		blocks = append(blocks, block.String())
	}

	parts := []string{}
	current := header
	for _, block := range blocks {
		size := utf8.RuneCountInString(block)
		if utf8.RuneCountInString(current)+size > TelegramLimit && strings.TrimSpace(current) != "" {
			parts = append(parts, trimEnd(current))
			current = ""
		}
		if size > TelegramLimit {
			parts = append(parts, splitChars(block, TelegramLimit)...)

			continue
		}
		current += block
	}
	if strings.TrimSpace(current) != "" {
		parts = append(parts, trimEnd(current))
	}

	return parts
}

// TelegraphNodes writes Telegraph's node format for `createPage` (`content`): an array of nodes.
// The maps give the members in alphabetical order, as the Rust service wrote them.
func TelegraphNodes(periodLabel string, items []contract.DigestItemView) (json.RawMessage, error) {
	node := func(tag string, children ...any) map[string]any {
		return map[string]any{"tag": tag, "children": children}
	}
	nodes := []any{node("p", node("em", periodLabel))}
	var rubric *string
	for _, item := range VisibleItems(items) {
		if rubric == nil || *rubric != item.Rubric {
			nodes = append(nodes, node("h3", item.Rubric))
			rubric = &item.Rubric
		}
		nodes = append(nodes,
			node("h4", fmt.Sprintf("%d. %s", item.No, item.Title)),
			node("p", item.Body))
		if len(item.Links) > 0 {
			anchors := make([]any, len(item.Links))
			for index, link := range item.Links {
				anchor := node("a", fmt.Sprintf("[%d] ", index+1))
				anchor["attrs"] = map[string]any{"href": link}
				anchors[index] = anchor
			}
			nodes = append(nodes, node("p", anchors...))
		}
	}

	return contract.Marshal(nodes)
}

// NeedsTelegraph says whether the digest needs a Telegraph page: more than one Telegram part.
func NeedsTelegraph(parts []string) bool { return len(parts) > 1 }

func escapeHTML(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
}

func escapeAttribute(text string) string {
	return strings.ReplaceAll(escapeHTML(text), `"`, "&quot;")
}

func trimEnd(text string) string { return strings.TrimRightFunc(text, unicode.IsSpace) }

// splitChars splits on line boundaries where possible; a line longer than the limit is cut hard.
func splitChars(text string, limit int) []string {
	var parts []string
	current := ""
	for _, line := range strings.SplitAfter(text, "\n") {
		size := utf8.RuneCountInString(line)
		if utf8.RuneCountInString(current)+size > limit && current != "" {
			parts = append(parts, current)
			current = ""
		}
		if size > limit {
			for chunk := range slices.Chunk([]rune(line), limit) {
				parts = append(parts, string(chunk))
			}
		} else {
			current += line
		}
	}
	if current != "" {
		parts = append(parts, current)
	}

	return parts
}
