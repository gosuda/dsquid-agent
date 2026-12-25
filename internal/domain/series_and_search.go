package domain

import (
	"fmt"
	"strings"
	"time"
)

// ValidateEventInterval enforces CAL-002 and PROD-005 native interval rules:
// - All-day / multiday native events use YYYY-MM-DD dates with exclusive end > start.
// - Timed native events resolve to end > start.
func ValidateEventInterval(allDay bool, startAt, endAt string) error {
	if allDay {
		s, err1 := time.Parse("2006-01-02", startAt)
		e, err2 := time.Parse("2006-01-02", endAt)
		if err1 != nil || err2 != nil {
			return NewFieldError(ErrInvalidLocalTime, "start_at", "all-day events require YYYY-MM-DD start and exclusive end dates")
		}
		if !e.After(s) {
			return NewFieldError(ErrInvalidInput, "end_at", "all-day or multiday exclusive end date must be after start date")
		}
		return nil
	}
	s, err1 := time.Parse(time.RFC3339, startAt)
	e, err2 := time.Parse(time.RFC3339, endAt)
	if err1 != nil || err2 != nil {
		return NewFieldError(ErrInvalidLocalTime, "start_at", "timed events require RFC3339 timestamps with explicit offset")
	}
	if !e.After(s) {
		return NewFieldError(ErrInvalidInput, "end_at", "timed event end must be later than start")
	}
	return nil
}

// MaterializeSeriesOccurrences generates bounded task occurrences from a TaskSeries
// up to horizonDate (YYYY-MM-DD), honoring CadenceCalendar vs CadenceAfterCompletion
// and MissedRetain vs MissedSkip vs MissedRollForward without punitive overdue scoring (DOM-005).
func MaterializeSeriesOccurrences(series TaskSeries, completedDates map[string]bool, lastCompletedDate, asOfDate, horizonDate string) ([]Task, error) {
	if err := ValidateTitle(series.Title); err != nil {
		return nil, err
	}
	if series.IntervalDays < 1 || series.IntervalDays > 366 {
		return nil, NewFieldError(ErrInvalidInput, "interval_days", "series interval_days must be 1..366")
	}
	anchor, err := time.Parse("2006-01-02", series.AnchorDate)
	if err != nil {
		return nil, NewFieldError(ErrInvalidLocalTime, "anchor_date", "invalid YYYY-MM-DD anchor_date")
	}
	asOf, err := time.Parse("2006-01-02", asOfDate)
	if err != nil {
		return nil, NewFieldError(ErrInvalidLocalTime, "as_of_date", "invalid YYYY-MM-DD as_of_date")
	}
	horizon, err := time.Parse("2006-01-02", horizonDate)
	if err != nil || horizon.Before(anchor) {
		return nil, NewFieldError(ErrInvalidLocalTime, "horizon_date", "horizon_date must be >= anchor_date")
	}
	if !series.Active {
		return nil, nil
	}

	// After-completion cadence schedules strictly relative to latest completion (DOM-005).
	if series.Cadence == CadenceAfterCompletion {
		base := anchor
		if lastCompletedDate != "" {
			if lc, parseErr := time.Parse("2006-01-02", lastCompletedDate); parseErr == nil {
				base = lc.AddDate(0, 0, series.IntervalDays)
			}
		}
		if base.Before(asOf) && series.MissedPolicy == MissedRollForward {
			base = asOf
		}
		if base.After(horizon) {
			return nil, nil
		}
		occKey := base.Format("2006-01-02")
		return []Task{
			{
				ID:            fmt.Sprintf("%s:%s", series.ID, occKey),
				Revision:      0,
				Title:         series.Title,
				State:         TaskReady,
				SeriesID:      series.ID,
				OccurrenceKey: occKey,
				Deadline:      &DeadlineValue{Kind: "date", Date: occKey},
			},
		}, nil
	}

	out := make([]Task, 0, 16)
	rolledAdded := false
	for cur := anchor; !cur.After(horizon); cur = cur.AddDate(0, 0, series.IntervalDays) {
		key := cur.Format("2006-01-02")
		if completedDates[key] {
			continue
		}
		if cur.Before(asOf) {
			switch series.MissedPolicy {
			case MissedSkip:
				continue
			case MissedRollForward:
				if !rolledAdded {
					rolledKey := asOf.Format("2006-01-02")
					out = append(out, Task{
						ID:            fmt.Sprintf("%s:%s", series.ID, rolledKey),
						Revision:      0,
						Title:         series.Title,
						State:         TaskReady,
						SeriesID:      series.ID,
						OccurrenceKey: key, // preserve original occurrence identity (DOM-005)
						Deadline:      &DeadlineValue{Kind: "date", Date: rolledKey},
					})
					rolledAdded = true
				}
				continue
			case MissedRetain:
				// Retain distinct occurrence without shame/debt framing
			}
		}
		if rolledAdded && cur.Equal(asOf) {
			continue
		}
		out = append(out, Task{
			ID:            fmt.Sprintf("%s:%s", series.ID, key),
			Revision:      0,
			Title:         series.Title,
			State:         TaskReady,
			SeriesID:      series.ID,
			OccurrenceKey: key,
			Deadline:      &DeadlineValue{Kind: "date", Date: key},
		})
	}
	return out, nil
}

// FilterAndSearchTasks runs an unlocked in-memory search across task titles,
// next actions, notes, context tags, and checklist steps without maintaining
// a plaintext SQLite index (PROD-004, PRV-007).
func FilterAndSearchTasks(tasks []Task, query string, includeArchived bool, stateFilter TaskState) []Task {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]Task, 0, len(tasks))
	for _, tk := range tasks {
		if tk.Archived && !includeArchived {
			continue
		}
		if stateFilter != "" && tk.State != stateFilter {
			continue
		}
		if q == "" {
			out = append(out, tk)
			continue
		}
		matched := strings.Contains(strings.ToLower(tk.Title), q) ||
			strings.Contains(strings.ToLower(tk.NextAction), q) ||
			strings.Contains(strings.ToLower(tk.Notes), q) ||
			strings.Contains(strings.ToLower(tk.ContextTag), q)
		if !matched {
			for _, item := range tk.Checklist {
				if strings.Contains(strings.ToLower(item.Text), q) {
					matched = true
					break
				}
			}
		}
		if matched {
			out = append(out, tk)
		}
	}
	return out
}
