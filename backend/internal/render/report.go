// The morning and the weekly report as text a person reads: plain for a terminal (`hdctl
// report`), Markdown for the notes exported to Obsidian. One wording for both.

package render

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"homedeck-server/backend/internal/contract"
)

// Style is how a report is laid out.
type Style int

// The styles.
const (
	StylePlain Style = iota
	StyleMarkdown
)

func (s Style) indent() string {
	if s == StyleMarkdown {
		return ""
	}

	return "  "
}

// gap is the empty line Markdown wants between a heading, a paragraph and a list.
func (s Style) gap() string {
	if s == StyleMarkdown {
		return "\n"
	}

	return ""
}

const momentLayout = "2006-01-02 15:04:05 -07:00"

func moment(at contract.Timestamp, zone *time.Location) string {
	return at.In(zone).Format(momentLayout)
}

func heading(style Style, title string) string {
	if style == StyleMarkdown {
		return "# " + title + "\n"
	}

	return title + "\n"
}

func section(out *strings.Builder, style Style, title string, lines []string) {
	if len(lines) == 0 {
		return
	}
	bullet := "  "
	if style == StyleMarkdown {
		fmt.Fprintf(out, "\n## %s\n\n", title)
		bullet = "- "
	} else {
		fmt.Fprintf(out, "\n%s\n", title)
	}
	for _, line := range lines {
		out.WriteString(bullet + line + "\n")
	}
}

// lines writes one line for each item.
func lines[T any](items []T, line func(T) string) []string {
	result := make([]string, len(items))
	for index, item := range items {
		result[index] = line(item)
	}

	return result
}

func finding(item contract.Finding) string {
	line := item.Code
	if item.Subject != nil {
		line += " " + *item.Subject
	}
	if item.Value != nil {
		line += " (" + strconv.FormatFloat(*item.Value, 'f', -1, 64) + ")"
	}

	return line
}

// Bytes writes a size in the largest unit that fits.
func Bytes(count uint64) string {
	units := [...]string{"B", "KiB", "MiB", "GiB", "TiB"}
	value, unit := float64(count), 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%d B", count)
	}

	return fmt.Sprintf("%.1f %s", value, units[unit])
}

// StatusWord names a spending status.
func StatusWord(status contract.SpendingStatus) string {
	switch status {
	case contract.SpendingFree:
		return "free, not limited"
	case contract.SpendingUnlimited:
		return "paid, no limit set"
	case contract.SpendingOK:
		return "ok"
	case contract.SpendingWarning:
		return "WARNING"
	case contract.SpendingLimitReached:
		return "LIMIT REACHED"
	default:
		return ""
	}
}

// ChainWord names a chain's state.
func ChainWord(state contract.ChainState) string {
	switch state {
	case contract.ChainOK:
		return "ok"
	case contract.ChainDegraded:
		return "answers come from the weaker models"
	case contract.ChainExhausted:
		return "no model of the chain answered"
	default:
		return ""
	}
}

// SummaryLines is one line per alias and per chain that is not fine, for the morning report.
func SummaryLines(report *contract.SpendingReport) []string {
	result := lines(report.Aliases, func(alias contract.AliasSpending) string {
		tokens := alias.TokensIn + alias.TokensOut
		if alias.Limit != nil {
			return fmt.Sprintf("%s: %d of %d tokens - %s",
				alias.Alias, tokens, *alias.Limit, StatusWord(alias.Status))
		}

		return fmt.Sprintf("%s: %d tokens - %s", alias.Alias, tokens, StatusWord(alias.Status))
	})
	for _, chain := range report.Chains {
		if chain.State != contract.ChainOK {
			result = append(result, fmt.Sprintf("chain %s: %s", chain.Alias, ChainWord(chain.State)))
		}
	}

	return result
}

// WeekLines is one line per alias for the weekly report.
func WeekLines(weeks []contract.SpendingWeek) []string {
	return lines(weeks, func(week contract.SpendingWeek) string {
		return fmt.Sprintf(
			"%s: %d tokens, %d days at the limit, %d days near it, %d refused, %d degraded, %d exhausted",
			week.Alias, week.Tokens, week.DaysAtLimit, week.DaysWarned, week.Refused,
			week.Degraded, week.Exhausted)
	})
}

// Morning writes the morning report as text, its times in zone.
func Morning(report *contract.MorningReport, zone *time.Location, style Style) string {
	optionalTime := func(at *contract.Timestamp) string {
		if at == nil {
			return "-"
		}

		return moment(*at, zone)
	}
	var out strings.Builder
	out.WriteString(heading(style, "Morning report, "+moment(report.At, zone)))
	out.WriteString(style.gap())
	if report.Verdict == contract.VerdictFine {
		out.WriteString("Verdict: fine\n")
	} else {
		out.WriteString("Verdict: look at this\n")
		out.WriteString(style.gap())
		for _, reason := range report.Reasons {
			out.WriteString(style.indent() + "- " + finding(reason) + "\n")
		}
	}
	section(&out, style, "Services", lines(report.Services, func(item contract.ServiceHealth) string {
		return item.Service + ": " + item.State
	}))
	section(&out, style, "Volumes", lines(report.Volumes, func(item contract.VolumeFigure) string {
		return fmt.Sprintf("%s: %s free of %s (%.1f%%)",
			item.Volume, Bytes(item.FreeBytes), Bytes(item.TotalBytes), item.FreePercent)
	}))
	section(&out, style, "Backups", backupLines(report, optionalTime))
	section(&out, style, "Failures, 24 h", failureLines(report.Failures))
	section(&out, style, "Queues", lines(report.Queues, func(item contract.QueueDepth) string {
		return fmt.Sprintf("%s/%s: %d pending", item.Stream, item.Consumer, item.Pending)
	}))
	section(&out, style, "Collected", []string{fmt.Sprintf("%d messages, %d chats",
		report.Collected.Messages, report.Collected.Chats)})
	models := []string{"the spend log could not be read"}
	if report.ModelsKnown {
		models = lines(report.Models, func(row contract.UsageRow) string {
			return fmt.Sprintf("%s: %d requests, %d tokens, %d failures",
				row.ModelGroup, row.Requests, row.PromptTokens+row.CompletionTokens, row.Failures)
		})
	}
	section(&out, style, "Models, 24 h", models)
	if report.Spending != nil {
		section(&out, style, "Spending today", SummaryLines(report.Spending))
	}
	section(&out, style, "Next jobs", lines(report.NextJobs, func(job contract.NextJob) string {
		return job.Name + " at " + moment(job.At, zone)
	}))

	return trimEnd(out.String())
}

func backupLines(report *contract.MorningReport, optionalTime func(*contract.Timestamp) string) []string {
	backup := report.Backup
	size, result := "", ""
	if backup.LastBytes != nil {
		size = Bytes(*backup.LastBytes)
	}
	if backup.LastResult != nil {
		result = *backup.LastResult
	}
	restore := "never run"
	if ok := report.RestoreCheck.OK; ok != nil {
		restore = "failed"
		if *ok {
			restore = "ok"
		}
	}

	return []string{
		fmt.Sprintf("last %s %s %s, kept %d", optionalTime(backup.LastAt), size, result, backup.Kept),
		fmt.Sprintf("restore check %s %s", optionalTime(report.RestoreCheck.LastAt), restore),
	}
}

func failureLines(failures contract.FailureFigure) []string {
	result := []string{fmt.Sprintf("failed jobs: %d", failures.FailedJobs)}
	for _, item := range failures.Alerts {
		result = append(result, fmt.Sprintf("alert %s: %d", item.Name, item.Count))
	}
	for _, item := range failures.Processes {
		result = append(result, fmt.Sprintf("process %s: %d", item.Name, item.Count))
	}

	return result
}

// Weekly writes the weekly report as text, its times in zone.
func Weekly(report *contract.WeeklyReport, zone *time.Location, style Style) string {
	history := ""
	if !report.EnoughHistory {
		history = ", too little to compare"
	}
	var out strings.Builder
	out.WriteString(heading(style, fmt.Sprintf("Weekly report, %s to %s (%d days of history%s)",
		moment(report.WeekFrom, zone), moment(report.WeekTo, zone), report.HistoryDays, history)))
	section(&out, style, "Look at", lines(report.Observations, finding))
	speed := func(item contract.ProcessSpeed) string {
		return fmt.Sprintf("%s: %d runs, p50 %d ms, p95 %d ms",
			item.Process, item.Runs, item.P50MS, item.P95MS)
	}
	section(&out, style, "Slowest", lines(report.Slowest, speed))
	section(&out, style, "Slower than before", lines(report.Slower, speed))
	failure := func(item contract.FailureStat) string {
		return fmt.Sprintf("%s %s: %d of %d (%.1f%%)",
			item.Process, item.Error, item.Count, item.Runs, item.Percent)
	}
	section(&out, style, "Failures", lines(report.Failures, failure))
	section(&out, style, "New failures", lines(report.NewFailures, failure))
	section(&out, style, "Tools", rankingLines(report.Tools))
	section(&out, style, "Commands", rankingLines(report.Commands))
	section(&out, style, "Presets", rankingLines(report.Presets))
	section(&out, style, "Models", lines(report.Models, func(item contract.ModelWeek) string {
		return fmt.Sprintf("%s: %d calls, %d failed, %d fallbacks, %d tokens",
			item.Alias, item.Calls, item.Failed, item.Fallbacks, item.TokensIn+item.TokensOut)
	}))
	section(&out, style, "Spending", WeekLines(report.Spending))
	section(&out, style, "Growth", lines(report.Growth, func(item contract.GrowthLine) string {
		change := ""
		if item.ChangePercent != nil {
			change = fmt.Sprintf(" (%+.1f%%)", *item.ChangePercent)
		}

		return fmt.Sprintf("%s: %d%s", item.Subject, item.Current, change)
	}))
	section(&out, style, "Disk forecast",
		lines(report.DiskForecasts, func(item contract.DiskForecast) string {
			left := "not shrinking"
			if item.DaysLeft != nil {
				left = fmt.Sprintf("full in about %d days", *item.DaysLeft)
			}

			return fmt.Sprintf("%s: %s free, %s", item.Volume, Bytes(item.FreeBytes), left)
		}))

	return trimEnd(out.String())
}

func rankingLines(ranking contract.UsageRanking) []string {
	result := lines(ranking.Most, func(item contract.NameCount) string {
		return fmt.Sprintf("%s: %d", item.Name, item.Count)
	})
	if len(ranking.Never) > 0 {
		result = append(result, "never used: "+strings.Join(ranking.Never, ", "))
	}
	if len(ranking.Idle) > 0 {
		result = append(result, "silent this week: "+strings.Join(ranking.Idle, ", "))
	}

	return result
}
