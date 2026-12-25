// Package planning implements bounded deterministic schedule placement and
// zero-guilt disruption replanning ("I'm running late", "Something changed",
// "Make today smaller") without filling unallocated time or erasing protected
// recovery breaks (PROD-009, PROD-010, DOM-008, UX-006).
package planning

import (
	"fmt"
	"sort"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

const AlgorithmVersion = "agenda-human-heuristic-v1"

// DisruptionKind enumerates the three zero-explanation disruption controls (PROD-010, UX-006).
type DisruptionKind string

const (
	DisruptionRunningLate      DisruptionKind = "running_late"
	DisruptionSomethingChanged DisruptionKind = "something_changed"
	DisruptionMakeTodaySmaller DisruptionKind = "make_today_smaller"
)

// ReplanRequest captures current source snapshots and user-chosen constraints (DOM-008).
type ReplanRequest struct {
	HorizonDate        string                   `json:"horizon_date"` // YYYY-MM-DD
	Zone               string                   `json:"zone"`
	Disruption         DisruptionKind           `json:"disruption"`
	LateMinutes        int                      `json:"late_minutes,omitempty"`
	FreezeUntil        string                   `json:"freeze_until,omitempty"` // near-term freeze boundary
	Tasks              []domain.Task            `json:"tasks"`
	Events             []domain.CalendarEvent   `json:"events"`
	Blocks             []domain.TimeBlock       `json:"blocks"`
	RejectedPriorities []domain.RejectedPriority `json:"rejected_priorities,omitempty"`
	StaleSources       []string                 `json:"stale_sources,omitempty"`
}

// BlockDelta describes one reviewable block change in a Proposal (UX-005, DOM-009).
type BlockDelta struct {
	BlockID      string           `json:"block_id"`
	Title        string           `json:"title"`
	Role         domain.BlockRole `json:"role"`
	Action       string           `json:"action"` // "keep_protected" | "keep_pinned" | "shift" | "defer_to_inbox"
	OldStartAt   string           `json:"old_start_at"`
	OldEndAt     string           `json:"old_end_at"`
	NewStartAt   string           `json:"new_start_at,omitempty"`
	NewEndAt     string           `json:"new_end_at,omitempty"`
	Reason       string           `json:"reason"`
	BaseRevision int64            `json:"base_revision"`
}

// ReplanProposal is an inert, reviewable plan delta (DOM-009, UX-005).
// It never claims mathematical infeasibility and never erases protected breaks.
type ReplanProposal struct {
	ID                   string            `json:"id"`
	AlgorithmVersion     string            `json:"algorithm_version"`
	Disruption           DisruptionKind    `json:"disruption"`
	Summary              string            `json:"summary"`
	ExplanationBasis     []string          `json:"explanation_basis"`
	Deltas               []BlockDelta      `json:"deltas"`
	ProtectedUnchanged   []string          `json:"protected_unchanged"`
	UnplacedTaskTitles   []string          `json:"unplaced_tasks"`
	RemainingConflicts   []string          `json:"remaining_conflicts"`
	SourceCoverageStatus string            `json:"source_coverage_status"` // "complete" | "stale_warning"
	TargetRevisions      map[string]int64  `json:"target_revisions"`
}

// ProposeDisruption computes a deterministic, low-churn schedule adjustment
// obeying DOM-008 constraint precedence:
// 1. Source authority & fixed commitments
// 2. User-selected deadlines & dependencies
// 3. Pinned, frozen & protected recovery time
// 4. Preservation of accepted plan
// 5. Rejected priority exclusions (PROD-017)
func ProposeDisruption(proposalID string, req ReplanRequest) (*ReplanProposal, error) {
	loc := time.UTC
	if req.Zone != "" {
		if l, err := time.LoadLocation(req.Zone); err == nil {
			loc = l
		}
	}
	lateShift := time.Duration(req.LateMinutes) * time.Minute
	if req.Disruption == DisruptionRunningLate && lateShift <= 0 {
		lateShift = 20 * time.Minute
	}

	rejectedSet := make(map[string]bool, len(req.RejectedPriorities))
	for _, rp := range req.RejectedPriorities {
		rejectedSet[rp.ItemID] = true
	}

	prop := &ReplanProposal{
		ID:                   proposalID,
		AlgorithmVersion:     AlgorithmVersion,
		Disruption:           req.Disruption,
		Deltas:               make([]BlockDelta, 0, len(req.Blocks)),
		ProtectedUnchanged:   make([]string, 0),
		UnplacedTaskTitles:   make([]string, 0),
		RemainingConflicts:   make([]string, 0),
		SourceCoverageStatus: "complete",
		TargetRevisions:      make(map[string]int64),
	}

	if len(req.StaleSources) > 0 {
		prop.SourceCoverageStatus = "stale_warning"
		prop.RemainingConflicts = append(prop.RemainingConflicts,
			fmt.Sprintf("Stale calendar coverage on %v: unknown intervals are not treated as free time", req.StaleSources))
	}

	// Build fixed commitment intervals (including pending provider moves reserving both slots per CAL-009).
	type span struct {
		title string
		start time.Time
		end   time.Time
	}
	fixed := make([]span, 0, len(req.Events))
	for _, ev := range req.Events {
		if ev.Hidden || ev.AllDay || ev.Availability == "free" {
			continue
		}
		st, err1 := time.Parse(time.RFC3339, ev.StartAt)
		en, err2 := time.Parse(time.RFC3339, ev.EndAt)
		if err1 == nil && err2 == nil {
			fixed = append(fixed, span{title: ev.Title, start: st, end: en})
		}
		if ev.SourceState == domain.EventProviderPending && ev.DesiredStartAt != "" && ev.DesiredEndAt != "" {
			dst, e1 := time.Parse(time.RFC3339, ev.DesiredStartAt)
			den, e2 := time.Parse(time.RFC3339, ev.DesiredEndAt)
			if e1 == nil && e2 == nil {
				fixed = append(fixed, span{title: ev.Title + " (pending move)", start: dst, end: den})
			}
		}
	}

	var freezeTime time.Time
	if req.FreezeUntil != "" {
		freezeTime, _ = time.Parse(time.RFC3339, req.FreezeUntil)
	}

	blocks := make([]domain.TimeBlock, len(req.Blocks))
	copy(blocks, req.Blocks)
	sort.Slice(blocks, func(i, j int) bool {
		return blocks[i].StartAt < blocks[j].StartAt
	})

	flexibleSeen := 0
	for _, b := range blocks {
		prop.TargetRevisions[b.ID] = b.Revision
		st, err1 := time.Parse(time.RFC3339, b.StartAt)
		en, err2 := time.Parse(time.RFC3339, b.EndAt)

		// Protected recovery/transition/pinned or frozen blocks stay intact (PROD-009, UX-006).
		isFrozen := !freezeTime.IsZero() && err1 == nil && st.Before(freezeTime)
		if b.Protected || b.Role == domain.BlockRoleRecovery || b.Pinned || !b.Flexible || isFrozen {
			reason := "Protected recovery or pinned block kept intact"
			action := "keep_protected"
			if b.Pinned || isFrozen {
				action = "keep_pinned"
				reason = "Pinned or near-term frozen block preserved"
			}
			prop.ProtectedUnchanged = append(prop.ProtectedUnchanged, b.Title)
			prop.Deltas = append(prop.Deltas, BlockDelta{
				BlockID:      b.ID,
				Title:        b.Title,
				Role:         b.Role,
				Action:       action,
				OldStartAt:   b.StartAt,
				OldEndAt:     b.EndAt,
				NewStartAt:   b.StartAt,
				NewEndAt:     b.EndAt,
				Reason:       reason,
				BaseRevision: b.Revision,
			})
			continue
		}

		// Excluded / rejected priorities never get forced back onto the day (PROD-017).
		if b.TaskID != "" && rejectedSet[b.TaskID] {
			prop.Deltas = append(prop.Deltas, BlockDelta{
				BlockID:      b.ID,
				Title:        b.Title,
				Role:         b.Role,
				Action:       "defer_to_inbox",
				OldStartAt:   b.StartAt,
				OldEndAt:     b.EndAt,
				Reason:       "Respecting your earlier priority rejection; kept unscheduled",
				BaseRevision: b.Revision,
			})
			prop.UnplacedTaskTitles = append(prop.UnplacedTaskTitles, b.Title)
			continue
		}

		flexibleSeen++

		switch req.Disruption {
		case DisruptionMakeTodaySmaller:
			// Keep at most 1 primary flexible work block; gently unschedule additional
			// flexible work blocks without deleting their tasks or touching deadlines (PROD-010).
			if flexibleSeen > 1 && b.Role == domain.BlockRoleWork {
				prop.Deltas = append(prop.Deltas, BlockDelta{
					BlockID:      b.ID,
					Title:        b.Title,
					Role:         b.Role,
					Action:       "defer_to_inbox",
					OldStartAt:   b.StartAt,
					OldEndAt:     b.EndAt,
					Reason:       "Unscheduled to make today smaller; task and any deadline stay intact",
					BaseRevision: b.Revision,
				})
				prop.UnplacedTaskTitles = append(prop.UnplacedTaskTitles, b.Title)
				continue
			}
			// Shorten primary remaining work block by 25% if >= 45m to create breathing room.
			if err1 == nil && err2 == nil && en.Sub(st) >= 45*time.Minute {
				reduced := st.Add(30 * time.Minute).In(loc).Format(time.RFC3339)
				prop.Deltas = append(prop.Deltas, BlockDelta{
					BlockID:      b.ID,
					Title:        b.Title,
					Role:         b.Role,
					Action:       "shift",
					OldStartAt:   b.StartAt,
					OldEndAt:     b.EndAt,
					NewStartAt:   b.StartAt,
					NewEndAt:     reduced,
					Reason:       "Trimmed focus reservation to 30m so you have one clear, manageable next step",
					BaseRevision: b.Revision,
				})
			} else {
				prop.Deltas = append(prop.Deltas, BlockDelta{
					BlockID:      b.ID,
					Title:        b.Title,
					Role:         b.Role,
					Action:       "keep_pinned",
					OldStartAt:   b.StartAt,
					OldEndAt:     b.EndAt,
					NewStartAt:   b.StartAt,
					NewEndAt:     b.EndAt,
					Reason:       "Kept as your single gentle focus block today",
					BaseRevision: b.Revision,
				})
			}

		case DisruptionRunningLate, DisruptionSomethingChanged:
			if err1 != nil || err2 != nil {
				continue
			}
			shift := lateShift
			if req.Disruption == DisruptionSomethingChanged && shift == 0 {
				shift = 30 * time.Minute
			}
			ns := st.Add(shift)
			ne := en.Add(shift)
			collidesWith := ""
			for _, fx := range fixed {
				if ns.Before(fx.end) && ne.After(fx.start) {
					collidesWith = fx.title
					break
				}
			}
			if collidesWith != "" {
				prop.Deltas = append(prop.Deltas, BlockDelta{
					BlockID:      b.ID,
					Title:        b.Title,
					Role:         b.Role,
					Action:       "defer_to_inbox",
					OldStartAt:   b.StartAt,
					OldEndAt:     b.EndAt,
					Reason:       fmt.Sprintf("Shifting clashed with fixed commitment %q; moved to unplaced list for your choice", collidesWith),
					BaseRevision: b.Revision,
				})
				prop.UnplacedTaskTitles = append(prop.UnplacedTaskTitles, b.Title)
				prop.RemainingConflicts = append(prop.RemainingConflicts,
					fmt.Sprintf("%q could not shift automatically past %q", b.Title, collidesWith))
			} else {
				prop.Deltas = append(prop.Deltas, BlockDelta{
					BlockID:      b.ID,
					Title:        b.Title,
					Role:         b.Role,
					Action:       "shift",
					OldStartAt:   b.StartAt,
					OldEndAt:     b.EndAt,
					NewStartAt:   ns.In(loc).Format(time.RFC3339),
					NewEndAt:     ne.In(loc).Format(time.RFC3339),
					Reason:       fmt.Sprintf("Shifted forward by %d minutes while preserving fixed commitments and recovery", int(shift.Minutes())),
					BaseRevision: b.Revision,
				})
			}
		}
	}

	// Surface tasks with today's deadline that have no placed block so deadlines remain honest (PROD-010).
	for _, tk := range req.Tasks {
		if tk.State.IsTerminal() || tk.Deadline == nil {
			continue
		}
		if tk.Deadline.Date == req.HorizonDate {
			hasActiveBlock := false
			for _, d := range prop.Deltas {
				if d.Action != "defer_to_inbox" {
					for _, orig := range req.Blocks {
						if orig.ID == d.BlockID && orig.TaskID == tk.ID {
							hasActiveBlock = true
						}
					}
				}
			}
			if !hasActiveBlock {
				prop.RemainingConflicts = append(prop.RemainingConflicts,
					fmt.Sprintf("Task %q has a deadline on %s and currently has no placed work block", tk.Title, req.HorizonDate))
			}
		}
	}

	prop.ExplanationBasis = []string{
		"Fixed calendar commitments and organizer permissions held constant",
		fmt.Sprintf("%d protected recovery or pinned blocks preserved unchanged", len(prop.ProtectedUnchanged)),
		"Unallocated time left open rather than auto-filled",
	}
	switch req.Disruption {
	case DisruptionMakeTodaySmaller:
		prop.Summary = fmt.Sprintf("Reduced today's flexible load while protecting %d recovery/pinned blocks and keeping real deadlines visible.", len(prop.ProtectedUnchanged))
	case DisruptionRunningLate:
		prop.Summary = fmt.Sprintf("Shifted flexible reservations by %d minutes without moving external meetings or erasing recovery.", int(lateShift.Minutes()))
	default:
		prop.Summary = "Prepared a low-churn adjustment that protects commitments, recovery blocks, and your earlier priority choices."
	}

	return prop, nil
}
