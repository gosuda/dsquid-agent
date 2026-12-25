package calendar

import (
	"fmt"
	"sort"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

// CompatibilityEntry publishes per-workflow, per-provider operational support
// rather than claiming universal provider replacement (CAL-001, PROD-006).
type CompatibilityEntry struct {
	Workflow        string `json:"workflow"`
	NativeCalendar  string `json:"native_calendar"`
	GoogleCalendar  string `json:"google_calendar"`
	ExternalOthers  string `json:"external_others"`
	ExplicitLimits  string `json:"explicit_limits"`
}

// PublishedCompatibilityMatrix returns Agenda's declared calendar/task replacement matrix (CAL-001, PROD-006).
func PublishedCompatibilityMatrix() []CompatibilityEntry {
	return []CompatibilityEntry{
		{
			Workflow:       "Read & navigate (List/Day/Week/Month; timed, all-day, multiday)",
			NativeCalendar: "supported",
			GoogleCalendar: "supported_with_freshness_badge",
			ExternalOthers: "unsupported_out_of_scope",
			ExplicitLimits: "Stale or offline intervals remain visibly uncertain and are never treated as free time.",
		},
		{
			Workflow:       "Direct create/edit/cancel & private prep/recovery blocks",
			NativeCalendar: "supported",
			GoogleCalendar: "conditional_if_match_etag",
			ExternalOthers: "unsupported_out_of_scope",
			ExplicitLimits: "Private prep and recovery blocks stay local to Agenda and never enter shared descriptions.",
		},
		{
			Workflow:       "Recurrence (DAILY/WEEKLY/MONTHLY/YEARLY, instance/following/series)",
			NativeCalendar: "supported",
			GoogleCalendar: "supported_with_explicit_split",
			ExternalOthers: "unsupported_out_of_scope",
			ExplicitLimits: "BYSETPOS, sub-daily rules, and combined COUNT+UNTIL are retained read-only with explicit limits.",
		},
		{
			Workflow:       "Invitation & attendee RSVP (accepted/tentative/declined)",
			NativeCalendar: "no_implicit_external_mail",
			GoogleCalendar: "supported_own_rsvp_and_authorized_organizer",
			ExternalOthers: "unsupported_out_of_scope",
			ExplicitLimits: "Declining never requires or invents a personal or health justification; foreign organizer times are read-only.",
		},
		{
			Workflow:       "Portability (.ics import/export, task list import, full departure archive)",
			NativeCalendar: "supported",
			GoogleCalendar: "confirmed_projection_with_fidelity_report",
			ExternalOthers: "ics_import_export_only",
			ExplicitLimits: "Imports suppress VALARM, ATTENDEE invites, and remote ATTACH fetches; archives omit live credentials.",
		},
	}
}

// SplitSeriesFollowing implements CAL-005 "following" scope: splits an existing
// recurring series at splitOccurrenceKey so preceding occurrences and exceptions
// remain untouched while splitOccurrenceKey and later occurrences follow updatedRule.
func SplitSeriesFollowing(anchorDate string, orig RecurrenceRule, splitOccurrenceKey string, updated RecurrenceRule) (RecurrenceRule, string, RecurrenceRule, error) {
	if err := orig.Validate(); err != nil {
		return RecurrenceRule{}, "", RecurrenceRule{}, err
	}
	if err := updated.Validate(); err != nil {
		return RecurrenceRule{}, "", RecurrenceRule{}, err
	}
	anchor, err := time.Parse("2006-01-02", anchorDate)
	if err != nil {
		return RecurrenceRule{}, "", RecurrenceRule{}, domain.NewFieldError(domain.ErrInvalidLocalTime, "anchor_date", "invalid anchor_date")
	}
	splitAt, err := time.Parse("2006-01-02", splitOccurrenceKey)
	if err != nil || !splitAt.After(anchor) {
		return RecurrenceRule{}, "", RecurrenceRule{}, domain.NewFieldError(domain.ErrInvalidInput, "split_occurrence_key", "following split key must be a valid date after series anchor")
	}

	before := orig
	before.Count = 0
	before.UntilDate = splitAt.AddDate(0, 0, -1).Format("2006-01-02")
	before.Exclusions = make(map[string]bool)
	for k, v := range orig.Exclusions {
		if k < splitOccurrenceKey && v {
			before.Exclusions[k] = true
		}
	}
	before.Overrides = make(map[string]string)
	for k, v := range orig.Overrides {
		if k < splitOccurrenceKey {
			before.Overrides[k] = v
		}
	}

	after := updated
	if after.Exclusions == nil {
		after.Exclusions = make(map[string]bool)
	}
	if after.Overrides == nil {
		after.Overrides = make(map[string]string)
	}
	for k, v := range orig.Exclusions {
		if k >= splitOccurrenceKey && v {
			after.Exclusions[k] = true
		}
	}
	for k, v := range orig.Overrides {
		if k >= splitOccurrenceKey {
			after.Overrides[k] = v
		}
	}
	return before, splitOccurrenceKey, after, nil
}

// PreviewSeriesExceptions lists existing moved overrides and canceled exclusions
// before a series-wide edit is committed so they are never silently erased (CAL-005).
func PreviewSeriesExceptions(rule RecurrenceRule) []string {
	notes := make([]string, 0, len(rule.Exclusions)+len(rule.Overrides))
	for k, on := range rule.Exclusions {
		if on {
			notes = append(notes, fmt.Sprintf("Canceled occurrence %s will remain tombstoned", k))
		}
	}
	for k, dest := range rule.Overrides {
		notes = append(notes, fmt.Sprintf("Moved occurrence %s -> %s preserved unless explicitly reset", k, dest))
	}
	sort.Strings(notes)
	return notes
}
