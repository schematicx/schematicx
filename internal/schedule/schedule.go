// Package schedule parses the cron schedules that start work items at a station and finds when they next run.
// Recreates CronExpression, Schedule.parse and nextRuns of the Kotlin engine.
package schedule

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ErrShape is the error Parse gives for text that is neither five fields nor a known macro.
var ErrShape = errors.New("not five fields or a known macro")

// searchYears bounds the search for a next run; it covers the 28-year cycle of a date such as Monday 29 February.
const searchYears = 50

var macros = map[string]string{
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
	"@monthly":  "0 0 1 * *",
	"@weekly":   "0 0 * * 0",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@hourly":   "0 * * * *",
}

var (
	monthNames   = []string{"JAN", "FEB", "MAR", "APR", "MAY", "JUN", "JUL", "AUG", "SEP", "OCT", "NOV", "DEC"}
	weekdayNames = []string{"SUN", "MON", "TUE", "WED", "THU", "FRI", "SAT"}
)

type field struct {
	name     string
	min, max int
	names    []string // names[i] stands for min+i
	question bool     // whether ? may stand for every value
}

var fields = [5]field{
	{name: "minute", min: 0, max: 59},
	{name: "hour", min: 0, max: 23},
	{name: "day of month", min: 1, max: 31, question: true},
	{name: "month", min: 1, max: 12, names: monthNames},
	{name: "day of week", min: 0, max: 7, names: weekdayNames, question: true},
}

// Cron is a parsed schedule: the set of values each of its five fields matches. A date matches when both its day of
// month and its day of week match, not either one as in Vixie cron.
type Cron struct {
	minute, hour, dayOfMonth, month, dayOfWeek uint64
}

// Parse reads a five-field cron string (minute, hour, day of month, month, day of week) or one of the macros @yearly,
// @annually, @monthly, @weekly, @daily, @midnight and @hourly. Fields take *, lists, a-b, a/b and a-b/c; month and
// weekday names; ? in the two day fields; and 0 or 7 for Sunday. Text of the wrong shape gives an error wrapping
// ErrShape; any other error says which field is at fault and why.
func Parse(text string) (Cron, error) {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "@") {
		expanded, ok := macros[strings.ToLower(text)]
		if !ok {
			return Cron{}, fmt.Errorf("unknown macro %s: %w", text, ErrShape)
		}
		text = expanded
	}
	parts := strings.Fields(text)
	if len(parts) != len(fields) {
		return Cron{}, fmt.Errorf("%d fields: %w", len(parts), ErrShape)
	}
	var sets [5]uint64
	for i, part := range parts {
		set, err := fields[i].parse(part)
		if err != nil {
			return Cron{}, err
		}
		sets[i] = set
	}
	if sets[4]&(1<<7) != 0 {
		sets[4] = sets[4]&^(1<<7) | 1
	}
	return Cron{minute: sets[0], hour: sets[1], dayOfMonth: sets[2], month: sets[3], dayOfWeek: sets[4]}, nil
}

func (f field) parse(text string) (uint64, error) {
	var set uint64
	for item := range strings.SplitSeq(text, ",") {
		bits, err := f.parseItem(item)
		if err != nil {
			return 0, err
		}
		set |= bits
	}
	return set, nil
}

func (f field) parseItem(item string) (uint64, error) {
	rangePart, stepPart, stepped := strings.Cut(item, "/")
	lo, hi := f.min, f.max
	switch rangePart {
	case "*":
	case "?":
		if !f.question {
			return 0, fmt.Errorf("%s does not take ?", f.name)
		}
	default:
		first, last, isRange := strings.Cut(rangePart, "-")
		var err error
		if lo, err = f.value(first); err != nil {
			return 0, err
		}
		switch {
		case isRange:
			if hi, err = f.value(last); err != nil {
				return 0, err
			}
			if lo > hi {
				return 0, fmt.Errorf("%s range %s runs backwards", f.name, rangePart)
			}
		case !stepped:
			hi = lo
		}
	}
	step := 1
	if stepped {
		n, err := strconv.Atoi(stepPart)
		if err != nil || n < 1 {
			return 0, fmt.Errorf("%s step %q is not a whole number of at least 1", f.name, stepPart)
		}
		step = n
	}
	var bits uint64
	for v := lo; ; v += step {
		bits |= 1 << v
		if step > hi-v {
			break
		}
	}
	return bits, nil
}

func (f field) value(text string) (int, error) {
	for i, name := range f.names {
		if strings.EqualFold(text, name) {
			return f.min + i, nil
		}
	}
	n, err := strconv.Atoi(text)
	if err != nil {
		return 0, fmt.Errorf("%s %q is not a number", f.name, text)
	}
	if n < f.min || n > f.max {
		return 0, fmt.Errorf("%s %d is out of range %d-%d", f.name, n, f.min, f.max)
	}
	return n, nil
}

func has(set uint64, v int) bool { return set&(1<<v) != 0 }

func (c Cron) matchesDate(day time.Time) bool {
	return has(c.month, int(day.Month())) && has(c.dayOfMonth, day.Day()) && has(c.dayOfWeek, int(day.Weekday()))
}

// Next is the first run strictly after after, reading the schedule's wall-clock times in zone, or the zero time when
// there is none within fifty years. A time skipped by a daylight saving change runs shifted forward by the change, so
// 02:30 on a day the clock jumps from 02:00 to 03:00 runs at 03:30; a time repeated by one runs once.
func (c Cron) Next(after time.Time, zone *time.Location) time.Time {
	local := after.In(zone)
	first := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	end := first.AddDate(searchYears, 0, 0)
	for day := first; day.Before(end); day = day.AddDate(0, 0, 1) {
		if !c.matchesDate(day) {
			continue
		}
		if run := c.firstRunOn(day, after, zone); !run.IsZero() {
			return run
		}
	}
	return time.Time{}
}

// firstRunOn takes the earliest candidate of the day rather than the first in field order, as a shifted time skipped by
// daylight saving can land after a later wall-clock time.
func (c Cron) firstRunOn(day, after time.Time, zone *time.Location) time.Time {
	var best time.Time
	for h := 0; h < 24; h++ {
		if !has(c.hour, h) {
			continue
		}
		for m := 0; m < 60; m++ {
			if !has(c.minute, m) {
				continue
			}
			t := atWallClock(day, h, m, zone)
			if t.After(after) && (best.IsZero() || t.Before(best)) {
				best = t
			}
		}
	}
	return best
}

// NextRuns is the next n runs after after in zone, in order; fewer when the schedule stops running within the bound.
func (c Cron) NextRuns(after time.Time, zone *time.Location, n int) []time.Time {
	runs := make([]time.Time, 0, n)
	for len(runs) < n {
		next := c.Next(after, zone)
		if next.IsZero() {
			break
		}
		runs = append(runs, next)
		after = next
	}
	return runs
}

// atWallClock is h:m on day in zone. time.Date may resolve a wall-clock time skipped by daylight saving backwards
// (02:30 to 01:30) or forwards depending on the zone, so a backwards result is moved forward by what it fell short.
func atWallClock(day time.Time, h, m int, zone *time.Location) time.Time {
	t := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, zone)
	want := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, time.UTC)
	got := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, time.UTC)
	if short := want.Sub(got); short > 0 {
		return t.Add(short)
	}
	return t
}
