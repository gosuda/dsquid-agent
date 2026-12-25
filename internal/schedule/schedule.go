// Package schedule derives human schedule views (List, Day, Week, Month),
// links private preparation/travel/transition/recovery blocks to commitments,
// surfaces drift when an appointment moves, and marks stale provider coverage
// without treating unknown intervals as free time (ARC-006, PROD-007, PROD-012, UX-002, UX-004).
package schedule

import (
	"fmt"
	"sort"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

// EntryKind distinguishes appointments, private reservations, deadlines, and stale intervals (UX-004).
type EntryKind string

const (
	EntryAppointment    EntryKind = "appointment"
	EntryPendingMove    EntryKind = "pending_provider_move"
	EntryTimeBlock      EntryKind = "time_block"
	EntryTaskDeadline   EntryKind = "task_deadline"
	EntryStaleCoverage  EntryKind = "stale_coverage"
)

// TimelineEntry is a single inspectable schedule row usable identically across
// List, Day, Week, and Month views without color-only encoding (UX-002, UX-004, UX-014).
type TimelineEntry struct {
	ID              string           `json:"id"`
	Kind            EntryKind        `json:"kind"`
	Title           string           `json:"title"`
	StartAt         string           `json:"start_at"`
	EndAt           string           `json:"end_at,omitempty"`
	Zone            string           `json:"zone,omitempty"`
	AllDay          bool             `json:"all_day"`
	BlockRole       domain.BlockRole `json:"block_role,omitempty"`
	Protected       bool             `json:"protected"`
	SourceAuthority string           `json:"source_authority"`
	SyncState       string           `json:"sync_state"`
	EditableByOwner bool             `json:"editable_by_owner"`
	LinkedID        string           `json:"linked_id,omitempty"`
}

// StaleWindow marks a calendar source horizon whose freshness is unverified (PROD-012, UX-004).
type StaleWindow struct {
	SourceID string `json:"source_id"`
	StartAt  string `json:"start_at"`
	EndAt    string `json:"end_at"`
	Reason   string `json:"reason"`
}

// BuildTimeline constructs a deterministic, sorted schedule projection that keeps
// appointments, pending provider moves (reserving both intervals per CAL-009),
// private blocks, task deadlines, and stale coverage explicitly separate.
func BuildTimeline(
	events []domain.CalendarEvent,
	blocks []domain.TimeBlock,
	tasks []domain.Task,
	staleWindows []StaleWindow,
) []TimelineEntry {
	entries := make([]TimelineEntry, 0, len(events)+len(blocks)+len(tasks)+len(staleWindows))

	for _, ev := range events {
		if ev.Hidden {
			continue
		}
		editable := ev.Source == "native" || ev.OrganizerSelf
		entries = append(entries, TimelineEntry{
			ID:              ev.ID,
			Kind:            EntryAppointment,
			Title:           ev.Title,
			StartAt:         ev.StartAt,
			EndAt:           ev.EndAt,
			Zone:            ev.Zone,
			AllDay:          ev.AllDay,
			SourceAuthority: ev.Source,
			SyncState:       string(ev.SourceState),
			EditableByOwner: editable,
		})
		// CAL-009: A pending provider move conservatively reserves both confirmed and desired slots!
		if ev.SourceState == domain.EventProviderPending && ev.DesiredStartAt != "" && ev.DesiredEndAt != "" {
			entries = append(entries, TimelineEntry{
				ID:              ev.ID + ":desired",
				Kind:            EntryPendingMove,
				Title:           ev.Title + " (desired move pending provider confirmation)",
				StartAt:         ev.DesiredStartAt,
				EndAt:           ev.DesiredEndAt,
				Zone:            ev.Zone,
				AllDay:          ev.AllDay,
				SourceAuthority: ev.Source,
				SyncState:       "pending_provider_hold",
				EditableByOwner: editable,
				LinkedID:        ev.ID,
			})
		}
	}

	for _, blk := range blocks {
		linked := blk.TaskID
		if linked == "" {
			linked = blk.LinkedEventID
		}
		entries = append(entries, TimelineEntry{
			ID:              blk.ID,
			Kind:            EntryTimeBlock,
			Title:           blk.Title,
			StartAt:         blk.StartAt,
			EndAt:           blk.EndAt,
			Zone:            blk.Zone,
			BlockRole:       blk.Role,
			Protected:       blk.Protected || blk.Role == domain.BlockRoleRecovery,
			SourceAuthority: "agenda_private_block",
			SyncState:       "accepted_by_owner",
			EditableByOwner: true,
			LinkedID:        linked,
		})
	}

	for _, tk := range tasks {
		if tk.Archived || tk.State.IsTerminal() || tk.Deadline == nil {
			continue
		}
		startKey := tk.Deadline.Date
		if startKey == "" {
			startKey = tk.Deadline.Instant
		}
		if startKey == "" {
			startKey = tk.Deadline.Local
		}
		if startKey == "" {
			continue
		}
		entries = append(entries, TimelineEntry{
			ID:              "deadline:" + tk.ID,
			Kind:            EntryTaskDeadline,
			Title:           tk.Title + " (Deadline — distinct from work block)",
			StartAt:         startKey,
			AllDay:          tk.Deadline.Kind == "date",
			SourceAuthority: "agenda_task_deadline",
			SyncState:       "accepted_by_owner",
			EditableByOwner: true,
			LinkedID:        tk.ID,
		})
	}

	for _, sw := range staleWindows {
		entries = append(entries, TimelineEntry{
			ID:              "stale:" + sw.SourceID,
			Kind:            EntryStaleCoverage,
			Title:           fmt.Sprintf("Unverified coverage (%s): %s", sw.SourceID, sw.Reason),
			StartAt:         sw.StartAt,
			EndAt:           sw.EndAt,
			SourceAuthority: sw.SourceID,
			SyncState:       "source_stale",
			EditableByOwner: false,
		})
	}

	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].StartAt < entries[j].StartAt
	})
	return entries
}

// LinkedBlockShift proposes moving a linked prep/travel/transition/recovery block
// coherently with its parent appointment while surfacing any collision (PROD-007, PROD-A06).
type LinkedBlockShift struct {
	BlockID       string           `json:"block_id"`
	Title         string           `json:"title"`
	Role          domain.BlockRole `json:"role"`
	OldStartAt    string           `json:"old_start_at"`
	OldEndAt      string           `json:"old_end_at"`
	ProposedStart string           `json:"proposed_start_at"`
	ProposedEnd   string           `json:"proposed_end_at"`
	ConflictWith  string           `json:"conflict_with,omitempty"`
}

// ProposeLinkedBlockShifts computes coherent shifts for private buffers linked
// to eventID when eventID moves from oldStart -> newStart without silently moving
// unrelated commitments or leaking private notes (PROD-007).
func ProposeLinkedBlockShifts(
	eventID, oldStart, newStart string,
	blocks []domain.TimeBlock,
	otherEvents []domain.CalendarEvent,
) ([]LinkedBlockShift, error) {
	os, err1 := time.Parse(time.RFC3339, oldStart)
	ns, err2 := time.Parse(time.RFC3339, newStart)
	if err1 != nil || err2 != nil {
		return nil, domain.NewFieldError(domain.ErrInvalidLocalTime, "start_at", "valid RFC3339 timestamps required to shift linked blocks")
	}
	delta := ns.Sub(os)
	out := make([]LinkedBlockShift, 0)

	for _, blk := range blocks {
		if blk.LinkedEventID != eventID {
			continue
		}
		bs, e1 := time.Parse(time.RFC3339, blk.StartAt)
		be, e2 := time.Parse(time.RFC3339, blk.EndAt)
		if e1 != nil || e2 != nil {
			continue
		}
		ps := bs.Add(delta)
		pe := be.Add(delta)
		conflict := ""
		for _, ev := range otherEvents {
			if ev.ID == eventID || ev.Hidden || ev.AllDay || ev.Availability == "free" {
				continue
			}
			es, ee1 := time.Parse(time.RFC3339, ev.StartAt)
			ee, ee2 := time.Parse(time.RFC3339, ev.EndAt)
			if ee1 == nil && ee2 == nil && ps.Before(ee) && pe.After(es) {
				conflict = ev.Title
				break
			}
		}
		out = append(out, LinkedBlockShift{
			BlockID:       blk.ID,
			Title:         blk.Title,
			Role:          blk.Role,
			OldStartAt:    blk.StartAt,
			OldEndAt:      blk.EndAt,
			ProposedStart: ps.Format(time.RFC3339),
			ProposedEnd:   pe.Format(time.RFC3339),
			ConflictWith:  conflict,
		})
	}
	return out, nil
}
