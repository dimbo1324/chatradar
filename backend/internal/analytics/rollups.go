// job.rollups: day to week and month roll-ups of the top-K terms, and chat_daily lines for
// days the streaming counters missed (the service was down). Only terms already in term_daily
// are rolled up, and only the K most frequent per chat survive. Everything is UTC.

package analytics

import (
	"context"
	"time"

	"homedeck-server/backend/internal/analytics/sketch"
	"homedeck-server/backend/internal/contract"
	"homedeck-server/backend/internal/platform"
)

const (
	settingLastRollup   = "analytics.rollups.last_run_at"
	defaultLookbackDays = 35
)

func utcDay(at time.Time) time.Time {
	year, month, day := at.UTC().Date()

	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// weekStart is the Monday of the day's week.
func weekStart(day time.Time) time.Time { return day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7)) }

func (h *jobHandler) rollUp(ctx context.Context, job contract.PeriodJob) error {
	now := time.Now().UTC()
	to := now
	if job.To != nil {
		to = job.To.Time
	}
	var from time.Time
	if job.From != nil {
		from = job.From.Time
	} else {
		var last contract.Timestamp
		found, err := h.store.Setting(ctx, settingLastRollup, &last)
		if err != nil {
			return err
		}
		if found {
			from = last.Time
		} else {
			from = utcDay(to).AddDate(0, 0, -defaultLookbackDays)
		}
	}
	if !from.Before(to) {
		platform.Skipped(ctx)

		return nil
	}
	firstDay, lastDay := utcDay(from), utcDay(to)

	// Today is left to the streaming counters: a line written here would be counted twice.
	var refreshed int64
	endDay := utcDay(now).AddDate(0, 0, -1)
	if lastDay.Before(endDay) {
		endDay = lastDay
	}
	if !endDay.Before(firstDay) {
		var err error
		if refreshed, err = h.store.FillChatDaily(ctx, firstDay, endDay.AddDate(0, 0, 1)); err != nil {
			return err
		}
	}

	weeks := 0
	for week := weekStart(firstDay); !week.After(lastDay); week = week.AddDate(0, 0, 7) {
		if err := h.store.RollUpTerms(ctx, "week", week, week.AddDate(0, 0, 7), sketch.Capacity); err != nil {
			return err
		}
		weeks++
	}
	months := 0
	month := firstDay.AddDate(0, 0, 1-firstDay.Day())
	for ; !month.After(lastDay); month = month.AddDate(0, 1, 0) {
		if err := h.store.RollUpTerms(ctx, "month", month, month.AddDate(0, 1, 0), sketch.Capacity); err != nil {
			return err
		}
		months++
	}

	if err := h.store.SetSetting(ctx, settingLastRollup, contract.At(to)); err != nil {
		return err
	}
	platform.Note(ctx, "weeks", weeks)
	platform.Note(ctx, "months", months)
	platform.Note(ctx, "refreshed_chat_days", refreshed)

	return nil
}
