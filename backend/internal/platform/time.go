package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // the zones of server.toml must load on any machine
)

// DisplayTime writes an instant for the owner, in their zone.
func DisplayTime(at time.Time, zone *time.Location) string {
	return fmt.Sprintf("%s (%s)", at.In(zone).Format("2006-01-02 15:04:05 MST"), zone)
}

// HumanDuration writes a duration as `5 min`, `2 h 3 min` or `1 d 4 h`.
func HumanDuration(seconds int64) string {
	seconds = max(seconds, 0)
	days, hours, minutes := seconds/86_400, seconds%86_400/3600, seconds%3600/60
	switch {
	case days > 0:
		return fmt.Sprintf("%d d %d h", days, hours)
	case hours > 0:
		return fmt.Sprintf("%d h %d min", hours, minutes)
	default:
		return fmt.Sprintf("%d min", minutes)
	}
}

// LocalDayStart is the beginning of the day of the instant in the zone.
func LocalDayStart(at time.Time, zone *time.Location) time.Time {
	year, month, day := at.In(zone).Date()

	return time.Date(year, month, day, 0, 0, 0, 0, zone)
}

// DaysBefore is the same wall-clock time a number of days earlier.
func DaysBefore(at time.Time, days int, zone *time.Location) time.Time {
	return at.In(zone).AddDate(0, 0, -days)
}

// InDailyWindow says whether the instant falls in a window such as `01:00-07:00`, which may
// cross midnight.
func InDailyWindow(at time.Time, window string, zone *time.Location) bool {
	startText, endText, found := strings.Cut(window, "-")
	if !found {
		return false
	}
	start, startOK := parseClock(strings.TrimSpace(startText))
	end, endOK := parseClock(strings.TrimSpace(endText))
	if !startOK || !endOK {
		return false
	}
	local := at.In(zone)
	minute := local.Hour()*60 + local.Minute()
	if start <= end {
		return minute >= start && minute < end
	}

	return minute >= start || minute < end
}

func parseClock(text string) (int, bool) {
	hoursText, minutesText, found := strings.Cut(text, ":")
	if !found {
		return 0, false
	}
	hours, hoursErr := strconv.Atoi(hoursText)
	minutes, minutesErr := strconv.Atoi(minutesText)
	if hoursErr != nil || minutesErr != nil || hours < 0 || hours > 23 || minutes < 0 || minutes > 59 {
		return 0, false
	}

	return hours*60 + minutes, true
}

// TreeStats counts the files and bytes under a path.
type TreeStats struct{ Files, Bytes uint64 }

// StatTree counts a file or a folder; a path that is not there is empty. Links are counted,
// not followed.
func StatTree(path string) (TreeStats, error) {
	var total TreeStats
	err := filepath.WalkDir(path, func(current string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		total.Files++
		if entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		info, err := os.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) {
			total.Files--

			return nil
		}
		if err != nil {
			return err
		}
		total.Bytes += uint64(info.Size())

		return nil
	})

	return total, err
}
