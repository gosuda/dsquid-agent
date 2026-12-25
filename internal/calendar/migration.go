// Package calendar implements RFC 5545 iCalendar (.ics) import preview,
// side-effect-free batch commit/undo, and fidelity-reported export + complete
// Agenda portable archive (PROD-006, CAL-006, CAL-017, CAL-018, PRV-019).
package calendar

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

// ImportRecordStatus classifies each parsed VEVENT/VTODO in an import preview (CAL-017).
type ImportRecordStatus string

const (
	ImportStatusMapped      ImportRecordStatus = "mapped"
	ImportStatusDuplicate   ImportRecordStatus = "duplicate"
	ImportStatusConflicting ImportRecordStatus = "conflicting"
	ImportStatusUnsupported ImportRecordStatus = "unsupported"
	ImportStatusRejected    ImportRecordStatus = "rejected"
)

// ImportPreviewEntry describes one parsed iCalendar item and any stripped side effects.
type ImportPreviewEntry struct {
	StableSourceKey   string             `json:"stable_source_key"`
	UID               string             `json:"uid"`
	RecurrenceKey     string             `json:"recurrence_key,omitempty"`
	Component         string             `json:"component"` // "VEVENT" | "VTODO"
	Title             string             `json:"title"`
	StartKind         TimeKind           `json:"start_kind"`
	StartValue        string             `json:"start_value"`
	EndValue          string             `json:"end_value,omitempty"`
	Zone              string             `json:"zone,omitempty"`
	RecurrenceRule    string             `json:"recurrence_rule,omitempty"`
	Status            ImportRecordStatus `json:"status"`
	SuppressedEffects []string           `json:"suppressed_effects,omitempty"` // e.g., VALARM ignored, ATTACH ignored, ATTENDEE invite suppressed
	Notes             []string           `json:"notes,omitempty"`
	RawPreservedProps map[string]string  `json:"raw_preserved_props,omitempty"`
}

// ImportPreview holds a deterministic, side-effect-free preview of an iCalendar payload (CAL-017).
type ImportPreview struct {
	PreviewID        string               `json:"preview_id"`
	ImportSourceID   string               `json:"import_source_id"`
	SourceDigest     string               `json:"source_digest"`
	TotalRecords     int                  `json:"total_records"`
	MappedCount      int                  `json:"mapped_count"`
	DuplicateCount   int                  `json:"duplicate_count"`
	ConflictCount    int                  `json:"conflict_count"`
	UnsupportedCount int                  `json:"unsupported_count"`
	RejectedCount    int                  `json:"rejected_count"`
	Entries          []ImportPreviewEntry `json:"entries"`
	SafetyGuarantees []string             `json:"safety_guarantees"`
}

// ExportFidelityReport documents fields that standard RFC 5545 iCalendar cannot
// natively represent or that were stripped for privacy (CAL-018, UX-011, PRV-006).
type ExportFidelityReport struct {
	ExportedEvents             int      `json:"exported_events"`
	ExportedTasks              int      `json:"exported_tasks"`
	ExcludedPrivatePrepCount   int      `json:"excluded_private_prep_count"`
	ExcludedRecoveryBlockCount int      `json:"excluded_recovery_block_count"`
	UnrepresentableFields      []string `json:"unrepresentable_fields"`
}

// ExportResult bundles the generated RFC 5545 .ics text with its explicit fidelity report.
type ExportResult struct {
	ICSContent     string               `json:"ics_content"`
	FidelityReport ExportFidelityReport `json:"fidelity_report"`
}

// PreviewICS parses an RFC 5545 iCalendar stream under CAL-006 host bounds
// (10 MiB max bytes, 10,000 top-level records, 64 KiB unfolded property limit)
// and enforces CAL-017 safety rules:
// - Never sends invitations on ATTENDEE/ORGANIZER lines
// - Never activates imported VALARM triggers
// - Never fetches remote ATTACH URIs
// - Reconciles repeated imports deterministically via (importSourceID, UID, RECURRENCE-ID)
func PreviewICS(previewID, importSourceID string, rawICS []byte, existingSourceKeys map[string]string) (*ImportPreview, error) {
	if strings.TrimSpace(importSourceID) == "" {
		return nil, domain.NewFieldError(domain.ErrInvalidInput, "import_source_id", "stable import_source_id is required")
	}
	if len(rawICS) > MaxImportBytes {
		return nil, domain.NewError(domain.ErrResourceLimit, "iCalendar import exceeds 10 MiB ceiling")
	}

	unfolded, err := unfoldICSLines(string(rawICS))
	if err != nil {
		return nil, err
	}

	sum := sha256.Sum256(rawICS)
	preview := &ImportPreview{
		PreviewID:      previewID,
		ImportSourceID: importSourceID,
		SourceDigest:   hex.EncodeToString(sum[:]),
		Entries:        make([]ImportPreviewEntry, 0),
		SafetyGuarantees: []string{
			"Zero outgoing invitations sent (ATTENDEE/ORGANIZER kept inert)",
			"Zero inherited VALARM notifications activated without explicit consent",
			"Zero remote ATTACH URLs fetched",
		},
	}

	seenInBatch := make(map[string]bool)
	var inComponent string
	inAlarm := false
	var cur ImportPreviewEntry

	resetEntry := func(comp string) {
		cur = ImportPreviewEntry{
			Component:         comp,
			StartKind:         KindInstant,
			RawPreservedProps: make(map[string]string),
		}
	}

	for _, line := range unfolded {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		upper := strings.ToUpper(trimmed)

		switch {
		case upper == "BEGIN:VALARM":
			if inComponent != "" {
				inAlarm = true
				cur.SuppressedEffects = appendUnique(cur.SuppressedEffects, "Inherited VALARM suppressed (not activated)")
			}
			continue
		case upper == "END:VALARM":
			inAlarm = false
			continue
		}
		if inAlarm {
			continue
		}

		if upper == "BEGIN:VEVENT" || upper == "BEGIN:VTODO" {
			if preview.TotalRecords >= MaxTopLevelRecords {
				return nil, domain.NewError(domain.ErrResourceLimit, "iCalendar import exceeds 10,000 top-level record ceiling")
			}
			comp := strings.TrimPrefix(upper, "BEGIN:")
			inComponent = comp
			resetEntry(comp)
			continue
		}

		if upper == "END:VEVENT" || upper == "END:VTODO" {
			if inComponent == "" {
				continue
			}
			preview.TotalRecords++
			finalizePreviewEntry(&cur, importSourceID, existingSourceKeys, seenInBatch, preview)
			inComponent = ""
			continue
		}

		if inComponent == "" {
			continue
		}

		name, params, val := splitICSProperty(trimmed)
		switch name {
		case "UID":
			cur.UID = val
		case "RECURRENCE-ID":
			cur.RecurrenceKey = val
		case "SUMMARY":
			cur.Title = unescapeICSText(val)
		case "DTSTART":
			kind, norm, zone := classifyICSTime(params, val)
			cur.StartKind = kind
			cur.StartValue = norm
			cur.Zone = zone
		case "DTEND", "DUE":
			_, norm, _ := classifyICSTime(params, val)
			cur.EndValue = norm
		case "RRULE":
			cur.RecurrenceRule = val
		case "ATTENDEE", "ORGANIZER":
			cur.SuppressedEffects = appendUnique(cur.SuppressedEffects, "External invitation/organizer side effects suppressed on import")
			cur.RawPreservedProps[name] = val
		case "ATTACH":
			cur.SuppressedEffects = appendUnique(cur.SuppressedEffects, "Remote attachment fetch blocked on import")
			cur.RawPreservedProps[name] = val
		default:
			// CAL-018: Preserve untouched source properties
			if name != "" {
				cur.RawPreservedProps[name] = val
			}
		}
	}

	return preview, nil
}

func finalizePreviewEntry(
	cur *ImportPreviewEntry,
	importSourceID string,
	existing map[string]string,
	seenInBatch map[string]bool,
	preview *ImportPreview,
) {
	if strings.TrimSpace(cur.UID) == "" {
		cur.Status = ImportStatusRejected
		cur.Notes = append(cur.Notes, "Missing stable UID; explicit duplicate resolution policy required (CAL-017)")
		preview.RejectedCount++
		preview.Entries = append(preview.Entries, *cur)
		return
	}
	if err := domain.ValidateTitle(cur.Title); err != nil {
		cur.Status = ImportStatusRejected
		cur.Notes = append(cur.Notes, "Invalid or empty SUMMARY title")
		preview.RejectedCount++
		preview.Entries = append(preview.Entries, *cur)
		return
	}

	cur.StableSourceKey = fmt.Sprintf("%s|%s|%s|%s", importSourceID, cur.Component, cur.UID, cur.RecurrenceKey)

	// Check unsupported recurrence grammar combinations (e.g., BYSETPOS or both COUNT and UNTIL)
	if cur.RecurrenceRule != "" {
		ru := strings.ToUpper(cur.RecurrenceRule)
		if (strings.Contains(ru, "COUNT=") && strings.Contains(ru, "UNTIL=")) || strings.Contains(ru, "BYSETPOS=") || strings.Contains(ru, "SECONDLY") {
			cur.Status = ImportStatusUnsupported
			cur.Notes = append(cur.Notes, "Retained with explicit editing limitation: unsupported RRULE clause (CAL-004)")
			preview.UnsupportedCount++
			preview.Entries = append(preview.Entries, *cur)
			return
		}
	}

	if seenInBatch[cur.StableSourceKey] {
		cur.Status = ImportStatusDuplicate
		cur.Notes = append(cur.Notes, "Duplicate UID/RECURRENCE-ID within same import stream")
		preview.DuplicateCount++
		preview.Entries = append(preview.Entries, *cur)
		return
	}
	seenInBatch[cur.StableSourceKey] = true

	if prevFingerprint, exists := existing[cur.StableSourceKey]; exists {
		newFingerprint := cur.Title + "|" + cur.StartValue + "|" + cur.EndValue
		if prevFingerprint == newFingerprint {
			cur.Status = ImportStatusDuplicate
			cur.Notes = append(cur.Notes, "Already imported with identical fields; repeat import is a safe no-op")
			preview.DuplicateCount++
		} else {
			cur.Status = ImportStatusConflicting
			cur.Notes = append(cur.Notes, "Existing imported record differs; requires explicit conflict choice")
			preview.ConflictCount++
		}
		preview.Entries = append(preview.Entries, *cur)
		return
	}

	if cur.StartKind == KindFloating {
		cur.Notes = append(cur.Notes, "Floating wall time preserved; choose a timezone before conflict-free placement (CAL-002)")
	}
	cur.Status = ImportStatusMapped
	preview.MappedCount++
	preview.Entries = append(preview.Entries, *cur)
}

// ExportICS generates an RFC 5545 VCALENDAR export while stripping private
// preparation notes and protected recovery annotations unless fullPrivateScope
// is explicitly authorized, and produces a transparent FidelityReport (CAL-018, UX-011, PRV-006).
func ExportICS(
	events []domain.CalendarEvent,
	tasks []domain.Task,
	blocks []domain.TimeBlock,
	genericBusyOnly bool,
	now time.Time,
) ExportResult {
	var b strings.Builder
	b.WriteString("BEGIN:VCALENDAR\r\n")
	b.WriteString("VERSION:2.0\r\n")
	b.WriteString("PRODID:-//Gosuda//Agenda Personal Assistant//EN\r\n")
	b.WriteString("CALSCALE:GREGORIAN\r\n")

	stamp := now.UTC().Format("20060102T150405Z")
	report := ExportFidelityReport{
		UnrepresentableFields: []string{
			"Agenda requested-involvement modes (PROD-018) are omitted from RFC 5545 VCALENDAR",
			"Device-owned Mindful focus cues and local suppression fences are omitted from RFC 5545 VCALENDAR",
			"Task next_action and duration ranges (min_minutes..max_minutes) require complete Agenda JSON archive for lossless round-trip",
		},
	}

	for _, ev := range events {
		if ev.Hidden {
			continue
		}
		if ev.PrivatePrepNotes != "" {
			report.ExcludedPrivatePrepCount++
		}
		pub := ev.PublicBusyShare(genericBusyOnly)
		b.WriteString("BEGIN:VEVENT\r\n")
		b.WriteString(fmt.Sprintf("UID:%s@agenda.local\r\n", ev.ID))
		b.WriteString(fmt.Sprintf("DTSTAMP:%s\r\n", stamp))
		b.WriteString(fmt.Sprintf("SUMMARY:%s\r\n", escapeICSText(pub["title"])))
		if st, err := time.Parse(time.RFC3339, ev.StartAt); err == nil {
			b.WriteString(fmt.Sprintf("DTSTART:%s\r\n", st.UTC().Format("20060102T150405Z")))
		}
		if en, err := time.Parse(time.RFC3339, ev.EndAt); err == nil {
			b.WriteString(fmt.Sprintf("DTEND:%s\r\n", en.UTC().Format("20060102T150405Z")))
		}
		if loc := pub["location"]; loc != "" {
			b.WriteString(fmt.Sprintf("LOCATION:%s\r\n", escapeICSText(loc)))
		}
		b.WriteString("END:VEVENT\r\n")
		report.ExportedEvents++
	}

	if !genericBusyOnly {
		for _, tk := range tasks {
			if tk.Archived {
				continue
			}
			b.WriteString("BEGIN:VTODO\r\n")
			b.WriteString(fmt.Sprintf("UID:%s@agenda.local\r\n", tk.ID))
			b.WriteString(fmt.Sprintf("DTSTAMP:%s\r\n", stamp))
			b.WriteString(fmt.Sprintf("SUMMARY:%s\r\n", escapeICSText(tk.Title)))
			status := "NEEDS-ACTION"
			switch tk.State {
			case domain.TaskActive:
				status = "IN-PROCESS"
			case domain.TaskDone:
				status = "COMPLETED"
			case domain.TaskDropped:
				status = "CANCELLED"
			}
			b.WriteString(fmt.Sprintf("STATUS:%s\r\n", status))
			if tk.Deadline != nil && tk.Deadline.Date != "" {
				b.WriteString(fmt.Sprintf("DUE;VALUE=DATE:%s\r\n", strings.ReplaceAll(tk.Deadline.Date, "-", "")))
			}
			b.WriteString("END:VTODO\r\n")
			report.ExportedTasks++
		}
	}

	for _, blk := range blocks {
		if blk.Protected || blk.Role == domain.BlockRoleRecovery || blk.Role == domain.BlockRolePreparation {
			report.ExcludedRecoveryBlockCount++
		}
	}

	b.WriteString("END:VCALENDAR\r\n")
	return ExportResult{
		ICSContent:     b.String(),
		FidelityReport: report,
	}
}

func unfoldICSLines(raw string) ([]string, error) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') {
			if len(out) == 0 {
				continue
			}
			merged := out[len(out)-1] + line[1:]
			if len(merged) > MaxUnfoldedPropertyLen {
				return nil, domain.NewError(domain.ErrResourceLimit, "unfolded iCalendar property exceeds 64 KiB ceiling")
			}
			out[len(out)-1] = merged
		} else {
			if len(line) > MaxUnfoldedPropertyLen {
				return nil, domain.NewError(domain.ErrResourceLimit, "iCalendar property exceeds 64 KiB ceiling")
			}
			out = append(out, line)
		}
	}
	return out, nil
}

func splitICSProperty(line string) (name, params, val string) {
	colon := strings.IndexByte(line, ':')
	if colon < 0 {
		return "", "", ""
	}
	left := line[:colon]
	val = line[colon+1:]
	semi := strings.IndexByte(left, ';')
	if semi < 0 {
		return strings.ToUpper(strings.TrimSpace(left)), "", val
	}
	return strings.ToUpper(strings.TrimSpace(left[:semi])), left[semi+1:], val
}

func classifyICSTime(params, val string) (TimeKind, string, string) {
	upParams := strings.ToUpper(params)
	val = strings.TrimSpace(val)

	if strings.Contains(upParams, "VALUE=DATE") || len(val) == 8 {
		if t, err := time.Parse("20060102", val); err == nil {
			return KindDate, t.Format("2006-01-02"), ""
		}
	}
	if strings.HasSuffix(val, "Z") {
		if t, err := time.Parse("20060102T150405Z", val); err == nil {
			return KindInstant, t.UTC().Format(time.RFC3339), "UTC"
		}
	}
	// Check TZID=...
	for _, part := range strings.Split(params, ";") {
		if strings.HasPrefix(strings.ToUpper(part), "TZID=") {
			tz := strings.Trim(part[5:], `"`)
			if loc, err := time.LoadLocation(tz); err == nil {
				if t, err := time.ParseInLocation("20060102T150405", val, loc); err == nil {
					return KindZoned, t.In(loc).Format(time.RFC3339), tz
				}
			}
			return KindZoned, val, tz
		}
	}
	// Floating wall clock without Z or TZID (CAL-002)
	return KindFloating, val, ""
}

func escapeICSText(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `;`, `\;`, `,`, `\,`, "\n", `\n`)
	return r.Replace(s)
}

func unescapeICSText(s string) string {
	r := strings.NewReplacer(`\n`, "\n", `\N`, "\n", `\,`, `,`, `\;`, `;`, `\\`, `\`)
	return r.Replace(s)
}

func appendUnique(list []string, item string) []string {
	for _, v := range list {
		if v == item {
			return list
		}
	}
	return append(list, item)
}
