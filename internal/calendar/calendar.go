// Package calendar implements typed civil/instant/zoned/floating time values,
// DST gap and fold disambiguation, host-bounded RFC 5545 recurrence expansion,
// and instance/following/series edit semantics (CAL-001..CAL-018).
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
	TZDataReferenceVersion = "iana-tzdata-2026a"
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
	TZDataVersion   string   `json:"tzdata_version,omitempty"`
	Provenance      string   `json:"provenance,omitempty"`
}

// ResolveInstant resolves a concrete instant for conflict checking.
// - Floating values refuse automatic conflict-free placement until a zone is chosen (CAL-002).
// - Nonexistent DST gap times return invalid_local_time (CAL-003).
// - Ambiguous DST fold times require an explicit "earlier" or "later" AmbiguityChoice (CAL-003).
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
		layoutUsed := "2006-01-02T15:04"
		t, err := time.ParseInLocation(layoutUsed, tv.Value, loc)
		if err != nil {
			layoutUsed = "2006-01-02T15:04:05"
			t, err = time.ParseInLocation(layoutUsed, tv.Value, loc)
			if err != nil {
				return time.Time{}, domain.NewFieldError(domain.ErrInvalidLocalTime, "value", "invalid local wall time")
			}
		}
		// Detect nonexistent DST spring-forward gap: wall clock formatted back in loc differs
		if t.In(loc).Format(layoutUsed) != tv.Value {
			return time.Time{}, domain.NewFieldError(domain.ErrInvalidLocalTime, "value", "nonexistent local time during DST spring-forward gap")
		}
		// Detect ambiguous DST fall-back fold: probe +/- 1h..2h in UTC to see if another distinct instant formats to the exact same local wall clock
		var matchingInstants []time.Time
		seenUnix := make(map[int64]bool)
		for _, delta := range []time.Duration{-2 * time.Hour, -1 * time.Hour, 0, 1 * time.Hour, 2 * time.Hour} {
			cand := t.UTC().Add(delta).In(loc)
			if cand.Format(layoutUsed) == tv.Value && !seenUnix[cand.Unix()] {
				seenUnix[cand.Unix()] = true
				matchingInstants = append(matchingInstants, cand)
			}
		}
		if len(matchingInstants) > 1 {
			sort.Slice(matchingInstants, func(i, j int) bool {
				return matchingInstants[i].Before(matchingInstants[j])
			})
			switch tv.AmbiguityChoice {
			case "earlier":
				return matchingInstants[0], nil
			case "later":
				return matchingInstants[len(matchingInstants)-1], nil
			default:
				return time.Time{}, domain.NewFieldError(domain.ErrInvalidLocalTime, "ambiguity_choice", "ambiguous repeated local time during DST fold requires ambiguity_choice = earlier or later")
			}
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
	ByWeekday  []time.Weekday    `json:"by_weekday,omitempty"`
	Additions  []string          `json:"additions,omitempty"`  // explicit RDATE YYYY-MM-DD additions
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

func startOfISOWeek(t time.Time) time.Time {
	offset := (int(t.Weekday()) + 6) % 7 // Monday = 0 .. Sunday = 6
	return t.AddDate(0, 0, -offset)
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

	weekdayFilter := make(map[time.Weekday]bool, len(rule.ByWeekday))
	for _, wd := range rule.ByWeekday {
		weekdayFilter[wd] = true
	}

	anchorWeekStart := startOfISOWeek(anchor)
	out := make([]ExpandedOccurrence, 0, 32)
	seenKeys := make(map[string]bool)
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

		weekMatches := true
		if len(weekdayFilter) > 0 && rule.Freq == FreqWeekly && rule.Interval > 1 {
			weeksElapsed := int(startOfISOWeek(curr).Sub(anchorWeekStart).Hours()/24) / 7
			weekMatches = weeksElapsed >= 0 && (weeksElapsed%rule.Interval == 0)
		}

		if weekMatches && (len(weekdayFilter) == 0 || weekdayFilter[curr.Weekday()]) {
			generated++
			key := curr.Format("2006-01-02")
			seenKeys[key] = true
			if !rule.Exclusions[key] {
				effective := key
				overridden := false
				if ov, ok := rule.Overrides[key]; ok {
					if len(ov) < 10 {
						return nil, domain.NewFieldError(domain.ErrInvalidLocalTime, "overrides", fmt.Sprintf("invalid override date %q for occurrence %s", ov, key))
					}
					effective = ov
					overridden = true
				}
				effTime, parseErr := time.Parse("2006-01-02", effective[:10])
				if parseErr != nil {
					return nil, domain.NewFieldError(domain.ErrInvalidLocalTime, "overrides", fmt.Sprintf("invalid override date %q for occurrence %s", effective, key))
				}
				if !effTime.Before(ws) && !effTime.After(we) {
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
		}

		if len(weekdayFilter) > 0 && rule.Freq == FreqWeekly {
			curr = curr.AddDate(0, 0, 1)
		} else {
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
	}

	for _, addDate := range rule.Additions {
		if seenKeys[addDate] || rule.Exclusions[addDate] {
			continue
		}
		at, parseErr := time.Parse("2006-01-02", addDate)
		if parseErr == nil && !at.Before(ws) && !at.After(we) {
			out = append(out, ExpandedOccurrence{
				SeriesID:      seriesID,
				OccurrenceKey: addDate,
				StartDate:     addDate,
			})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].StartDate < out[j].StartDate
	})
	return out, nil
}
