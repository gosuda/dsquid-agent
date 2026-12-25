// Package calendar implements typed civil/instant/zoned/floating time values,
// host-bounded RFC 5545 recurrence expansion, and instance/following/series
// edit semantics (CAL-001..CAL-018).
package calendar

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

// Host-enforced expansion ceilings (CAL-006).
const (
	MaxImportBytes         = 10 * 1024 * 1024
	MaxTopLevelRecords     = 10000
	MaxUnfoldedPropertyLen = 64 * 1024
	MaxReturnedOccurrences = 5000
	MaxExpansionDays       = 366
)

// TimeKind preserves the four distinct calendar value representations (CAL-002).
type TimeKind string

const (
	KindDate     TimeKind = "date"     // YYYY-MM-DD
	KindInstant  TimeKind = "instant"  // UTC RFC3339
	KindZoned    TimeKind = "zoned"    // Local wall time + explicit IANA zone
	KindFloating TimeKind = "floating" // Imported wall time without established zone
)

// TimeValue encodes one explicit calendar point or date without silent device-zone coercion (CAL-002, CAL-003).
type TimeValue struct {
	Kind            TimeKind `json:"kind"`
	Value           string   `json:"value"`                      // YYYY-MM-DD or YYYY-MM-DDTHH:MM:SS or RFC3339
	Zone            string   `json:"zone,omitempty"`             // Required for KindZoned
	AmbiguityChoice string   `json:"ambiguity_choice,omitempty"` // "earlier" | "later" for DST folds
	Provenance      string   `json:"provenance,omitempty"`
}

// ResolveInstant resolves a concrete instant for conflict checking. Floating values
// refuse automatic conflict-free placement until a zone is chosen (CAL-002).
func (tv TimeValue) ResolveInstant() (time.Time, error) {
	switch tv.Kind {
	case KindInstant:
		t, err := time.Parse(time.RFC3339, tv.Value)
		if err != nil {
			return time.Time{}, domain.NewFieldError(domain.ErrInvalidLocalTime, "value", "invalid RFC3339 instant")
		}
		return t.UTC(), nil
	case KindDate:
		t, err := time.Parse("2006-01-02", tv.Value)
		if err != nil {
			return time.Time{}, domain.NewFieldError(domain.ErrInvalidLocalTime, "value", "invalid YYYY-MM-DD date")
		}
		return t, nil
	case KindZoned:
		if strings.TrimSpace(tv.Zone) == "" {
			return time.Time{}, domain.NewFieldError(domain.ErrInvalidLocalTime, "zone", "zoned value requires explicit IANA timezone")
		}
		loc, err := time.LoadLocation(tv.Zone)
		if err != nil {
			return time.Time{}, domain.NewFieldError(domain.ErrInvalidLocalTime, "zone", fmt.Sprintf("unknown IANA timezone %q", tv.Zone))
		}
		t, err := time.ParseInLocation("2006-01-02T15:04", tv.Value, loc)
		if err != nil {
			t, err = time.ParseInLocation("2006-01-02T15:04:05", tv.Value, loc)
			if err != nil {
				return time.Time{}, domain.NewFieldError(domain.ErrInvalidLocalTime, "value", "invalid local wall time")
			}
		}
		// Detect nonexistent DST gap times: Format back in loc must match input wall clock
		formatted := t.In(loc).Format("2006-01-02T15:04")
		prefix := tv.Value
		if len(prefix) > 16 {
			prefix = prefix[:16]
		}
		if formatted != prefix {
			return time.Time{}, domain.NewFieldError(domain.ErrInvalidLocalTime, "value", "nonexistent local time during DST transition")
		}
		return t, nil
	case KindFloating:
		return time.Time{}, domain.NewFieldError(domain.ErrInvalidLocalTime, "kind", "floating time requires an explicit zone choice before placement")
	default:
		return time.Time{}, domain.NewFieldError(domain.ErrInvalidInput, "kind", "unknown calendar time kind")
	}
}

// RecurrenceScope enforces explicit scope selection on recurring edits (CAL-005).
type RecurrenceScope string

const (
	ScopeSingle    RecurrenceScope = "single"
	ScopeInstance  RecurrenceScope = "instance"
	ScopeFollowing RecurrenceScope = "following"
	ScopeSeries    RecurrenceScope = "series"
)

// Frequency defines the supported native recurrence frequencies (CAL-004).
type Frequency string

const (
	FreqDaily   Frequency = "DAILY"
	FreqWeekly  Frequency = "WEEKLY"
	FreqMonthly Frequency = "MONTHLY"
	FreqYearly  Frequency = "YEARLY"
)

// RecurrenceRule represents a bounded RFC 5545 recurrence rule (CAL-004).
type RecurrenceRule struct {
	Freq       Frequency         `json:"freq"`
	Interval   int               `json:"interval"` // >= 1
	Count      int               `json:"count,omitempty"`
	UntilDate  string            `json:"until_date,omitempty"` // YYYY-MM-DD; Count and UntilDate cannot both appear
	Exclusions map[string]bool   `json:"exclusions,omitempty"` // tombstoned occurrence keys (CAL-004)
	Overrides  map[string]string `json:"overrides,omitempty"`  // occurrenceKey -> moved start ISO
}

// Validate checks CAL-004 recurrence invariants.
func (r RecurrenceRule) Validate() error {
	if r.Interval < 1 {
		return domain.NewFieldError(domain.ErrInvalidInput, "interval", "recurrence interval must be >= 1")
	}
	if r.Count > 0 && r.UntilDate != "" {
		return domain.NewFieldError(domain.ErrInvalidInput, "recurrence", "count and until cannot both appear")
	}
	switch r.Freq {
	case FreqDaily, FreqWeekly, FreqMonthly, FreqYearly:
		return nil
	default:
		return domain.NewFieldError(domain.ErrInvalidInput, "freq", "unsupported recurrence frequency")
	}
}

// ExpandedOccurrence carries a stable original recurrence key across moves/edits (CAL-004).
type ExpandedOccurrence struct {
	SeriesID      string `json:"series_id"`
	OccurrenceKey string `json:"occurrence_key"`
	StartDate     string `json:"start_date"`
	Overridden    bool   `json:"overridden"`
}

// ExpandSeries materializes occurrences within [windowStart, windowEnd], enforcing
// the 366-day window ceiling and 5,000-occurrence cap (CAL-006).
func ExpandSeries(seriesID, anchorDate string, rule RecurrenceRule, windowStart, windowEnd string) ([]ExpandedOccurrence, error) {
	if err := rule.Validate(); err != nil {
		return nil, err
	}
	anchor, err := time.Parse("2006-01-02", anchorDate)
	if err != nil {
		return nil, domain.NewFieldError(domain.ErrInvalidLocalTime, "anchor_date", "invalid YYYY-MM-DD")
	}
	ws, err := time.Parse("2006-01-02", windowStart)
	if err != nil {
		return nil, domain.NewFieldError(domain.ErrInvalidLocalTime, "window_start", "invalid YYYY-MM-DD")
	}
	we, err := time.Parse("2006-01-02", windowEnd)
	if err != nil || we.Before(ws) {
		return nil, domain.NewFieldError(domain.ErrInvalidLocalTime, "window_end", "window_end must be >= window_start")
	}
	if int(we.Sub(ws).Hours()/24) > MaxExpansionDays {
		return nil, domain.NewError(domain.ErrCoverageIncomplete, "expansion window exceeds 366-day host ceiling")
	}

	var until time.Time
	hasUntil := false
	if rule.UntilDate != "" {
		u, err := time.Parse("2006-01-02", rule.UntilDate)
		if err != nil {
			return nil, domain.NewFieldError(domain.ErrInvalidLocalTime, "until_date", "invalid until_date")
		}
		until = u
		hasUntil = true
	}

	out := make([]ExpandedOccurrence, 0, 32)
	curr := anchor
	generated := 0
	for {
		if rule.Count > 0 && generated >= rule.Count {
			break
		}
		if hasUntil && curr.After(until) {
			break
		}
		if curr.After(we) {
			break
		}
		generated++
		key := curr.Format("2006-01-02")
		if !rule.Exclusions[key] {
			effective := key
			overridden := false
			if ov, ok := rule.Overrides[key]; ok {
				effective = ov
				overridden = true
			}
			effTime, parseErr := time.Parse("2006-01-02", effective[:10])
			if parseErr == nil && !effTime.Before(ws) && !effTime.After(we) {
				if len(out) >= MaxReturnedOccurrences {
					return out, domain.NewError(domain.ErrResourceLimit, "query exceeded 5000 returned occurrences ceiling")
				}
				out = append(out, ExpandedOccurrence{
					SeriesID:      seriesID,
					OccurrenceKey: key,
					StartDate:     effective,
					Overridden:    overridden,
				})
			}
		}

		switch rule.Freq {
		case FreqDaily:
			curr = curr.AddDate(0, 0, rule.Interval)
		case FreqWeekly:
			curr = curr.AddDate(0, 0, 7*rule.Interval)
		case FreqMonthly:
			curr = curr.AddDate(0, rule.Interval, 0)
		case FreqYearly:
			curr = curr.AddDate(rule.Interval, 0, 0)
		}
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].StartDate < out[j].StartDate
	})
	return out, nil
}
