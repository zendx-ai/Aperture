package workspace

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type rruleSpec struct {
	freq     string // MINUTELY | HOURLY | DAILY | WEEKLY
	interval int
	byDay    map[time.Weekday]bool
	byHour   map[int]bool
	byMinute map[int]bool
	count    int
	until    *time.Time
}

var rruleWeekdays = map[string]time.Weekday{
	"SU": time.Sunday,
	"MO": time.Monday,
	"TU": time.Tuesday,
	"WE": time.Wednesday,
	"TH": time.Thursday,
	"FR": time.Friday,
	"SA": time.Saturday,
}

func parseRRule(raw string) (rruleSpec, error) {
	spec := rruleSpec{interval: 1}
	cleaned := strings.TrimSpace(raw)
	cleaned = strings.TrimPrefix(cleaned, "RRULE:")
	if cleaned == "" {
		return spec, fmt.Errorf("rrule is required")
	}
	parts := strings.Split(cleaned, ";")
	for _, part := range parts {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok || k == "" || v == "" {
			return spec, fmt.Errorf("invalid rrule component %q", part)
		}
		k = strings.ToUpper(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch k {
		case "FREQ":
			f := strings.ToUpper(v)
			if f != "MINUTELY" && f != "HOURLY" && f != "DAILY" && f != "WEEKLY" {
				return spec, fmt.Errorf("unsupported RRULE FREQ %q", v)
			}
			spec.freq = f
		case "INTERVAL":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 366 {
				return spec, fmt.Errorf("RRULE INTERVAL must be 1..366")
			}
			spec.interval = n
		case "BYDAY":
			spec.byDay = map[time.Weekday]bool{}
			for _, tok := range strings.Split(v, ",") {
				wd, ok := rruleWeekdays[strings.ToUpper(strings.TrimSpace(tok))]
				if !ok {
					return spec, fmt.Errorf("invalid BYDAY token %q", tok)
				}
				spec.byDay[wd] = true
			}
		case "BYHOUR":
			spec.byHour = map[int]bool{}
			for _, tok := range strings.Split(v, ",") {
				h, err := strconv.Atoi(strings.TrimSpace(tok))
				if err != nil || h < 0 || h > 23 {
					return spec, fmt.Errorf("invalid BYHOUR value %q", tok)
				}
				spec.byHour[h] = true
			}
		case "BYMINUTE":
			spec.byMinute = map[int]bool{}
			for _, tok := range strings.Split(v, ",") {
				m, err := strconv.Atoi(strings.TrimSpace(tok))
				if err != nil || m < 0 || m > 59 {
					return spec, fmt.Errorf("invalid BYMINUTE value %q", tok)
				}
				spec.byMinute[m] = true
			}
		case "COUNT":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 100000 {
				return spec, fmt.Errorf("RRULE COUNT must be positive")
			}
			spec.count = n
		case "UNTIL":
			var parsed time.Time
			var err error
			if strings.HasSuffix(v, "Z") && len(v) == 16 {
				parsed, err = time.Parse("20060102T150405Z", v)
			} else {
				parsed, err = time.Parse(time.RFC3339, v)
			}
			if err != nil {
				return spec, fmt.Errorf("invalid RRULE UNTIL %q", v)
			}
			u := parsed.UTC()
			spec.until = &u
		default:
			return spec, fmt.Errorf("unsupported RRULE key %q", k)
		}
	}
	if spec.freq == "" {
		return spec, fmt.Errorf("RRULE FREQ is required")
	}
	return spec, nil
}

// nextRRuleOccurrence computes the earliest occurrence strictly after `after`
// using the schedule's IANA timezone so DST transitions stay aligned to wall time.
func nextRRuleOccurrence(spec rruleSpec, loc *time.Location, after time.Time) (time.Time, bool) {
	return nextRRuleOccurrenceAnchored(spec, loc, after, after)
}

// nextRRuleOccurrenceAnchored evaluates intervals relative to `anchor` rather
// than a late `after` timestamp so delayed ticks do not drift the cadence.
func nextRRuleOccurrenceAnchored(spec rruleSpec, loc *time.Location, anchor, after time.Time) (time.Time, bool) {
	if loc == nil {
		loc = time.UTC
	}
	if anchor.IsZero() {
		anchor = after
	}
	anchorLocal := anchor.In(loc).Truncate(time.Minute)
	local := after.In(loc).Truncate(time.Minute)
	candidate := local.Add(time.Minute)

	const maxMinutesScan = 366 * 24 * 60 * 2 // up to ~2 years
	for i := 0; i < maxMinutesScan; i++ {
		if spec.until != nil && candidate.UTC().After(*spec.until) {
			return time.Time{}, false
		}
		if matchesRRule(spec, anchorLocal, candidate) {
			return candidate.UTC(), true
		}
		if spec.freq == "DAILY" || spec.freq == "WEEKLY" {
			if len(spec.byDay) > 0 && !spec.byDay[candidate.Weekday()] {
				// Jump to next midnight in local TZ (guard DST gaps for strict progress).
				y, m, d := candidate.Date()
				next := time.Date(y, m, d+1, 0, 0, 0, 0, loc)
				if !next.After(candidate) {
					next = candidate.Add(24 * time.Hour)
				}
				candidate = next
				i += 24 * 59
				continue
			}
			if len(spec.byHour) > 0 && !spec.byHour[candidate.Hour()] {
				y, m, d := candidate.Date()
				next := time.Date(y, m, d, candidate.Hour()+1, 0, 0, 0, loc)
				if !next.After(candidate) {
					next = candidate.Add(time.Hour)
				}
				candidate = next
				i += 58
				continue
			}
		}
		candidate = candidate.Add(time.Minute)
	}
	return time.Time{}, false
}

func matchesRRule(spec rruleSpec, anchor, t time.Time) bool {
	if len(spec.byDay) > 0 && !spec.byDay[t.Weekday()] {
		return false
	}
	if len(spec.byHour) > 0 && !spec.byHour[t.Hour()] {
		return false
	}
	if len(spec.byMinute) > 0 && !spec.byMinute[t.Minute()] {
		return false
	}
	switch spec.freq {
	case "MINUTELY":
		diff := int(t.Sub(anchor).Minutes())
		return diff > 0 && diff%spec.interval == 0
	case "HOURLY":
		if len(spec.byMinute) == 0 && t.Minute() != anchor.Minute() {
			return false
		}
		diffHours := (t.Unix() - anchor.Unix()) / 3600
		if diffHours < 0 {
			return false
		}
		return diffHours%int64(spec.interval) == 0
	case "DAILY":
		if len(spec.byHour) == 0 && t.Hour() != anchor.Hour() {
			return false
		}
		if len(spec.byMinute) == 0 && t.Minute() != anchor.Minute() {
			return false
		}
		ay, am, ad := anchor.Date()
		ty, tm, td := t.Date()
		aDay := time.Date(ay, am, ad, 0, 0, 0, 0, time.UTC)
		tDay := time.Date(ty, tm, td, 0, 0, 0, 0, time.UTC)
		days := int(tDay.Sub(aDay).Hours() / 24)
		return days >= 0 && days%spec.interval == 0
	case "WEEKLY":
		if len(spec.byDay) == 0 && t.Weekday() != anchor.Weekday() {
			return false
		}
		if len(spec.byHour) == 0 && t.Hour() != anchor.Hour() {
			return false
		}
		if len(spec.byMinute) == 0 && t.Minute() != anchor.Minute() {
			return false
		}
		ay, am, ad := anchor.Date()
		ty, tm, td := t.Date()
		aDay := time.Date(ay, am, ad, 0, 0, 0, 0, time.UTC)
		tDay := time.Date(ty, tm, td, 0, 0, 0, 0, time.UTC)
		weeks := int(tDay.Sub(aDay).Hours() / (24 * 7))
		return weeks >= 0 && weeks%spec.interval == 0
	}
	return false
}

// applyScheduleJitter adds a deterministic jitter in [0, jitterSeconds] derived
// from scheduleID and occurrence timestamp so restarts never re-roll a slot.
func applyScheduleJitter(scheduleID string, slotUTC time.Time, jitterSeconds int) time.Time {
	if jitterSeconds <= 0 {
		return slotUTC
	}
	sum := sha256.Sum256([]byte(scheduleID + ":" + slotUTC.UTC().Format(time.RFC3339)))
	offset := binary.BigEndian.Uint64(sum[:8]) % uint64(jitterSeconds+1)
	return slotUTC.Add(time.Duration(offset) * time.Second)
}
