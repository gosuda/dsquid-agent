package googlecalendar

import (
	"fmt"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

// InboundEventFact carries one provider event observation inside a sync page (CAL-014).
type InboundEventFact struct {
	ObjectID string
	ETag     string
	StartAt  string
	EndAt    string
}

// RefreshGeneration stages a full provider mirror rebuild when a sync token expires,
// allowing absence-based pruning ONLY after the entire generation completes (CAL-014, CAL-A08).
type RefreshGeneration struct {
	GenerationID    string
	AccountID       string
	CalendarID      string
	SeenObjectIDs   map[string]bool
	AppliedPageKeys map[string]bool
	Completed       bool
}

// BeginFullRefresh starts an isolated full-refresh generation without deleting unseen
// mirrored events or touching native/pending state (CAL-014).
func (r *Reconciler) BeginFullRefresh(genID, acct, cal string) *RefreshGeneration {
	return &RefreshGeneration{
		GenerationID:    genID,
		AccountID:       acct,
		CalendarID:      cal,
		SeenObjectIDs:   make(map[string]bool),
		AppliedPageKeys: make(map[string]bool),
	}
}

// ApplyRefreshPage idempotently stages one inbound page with a durable pageKey
// while honoring deletion tombstones (CAL-014, CAL-015).
func (r *Reconciler) ApplyRefreshPage(gen *RefreshGeneration, pageKey string, facts []InboundEventFact, now time.Time) int {
	if gen.AppliedPageKeys[pageKey] {
		return 0 // Crash-safe idempotent page replay (CAL-014)
	}
	applied := 0
	for _, f := range facts {
		gen.SeenObjectIDs[f.ObjectID] = true
		if _, ok := r.MirrorConfirmed(gen.AccountID, gen.CalendarID, f.ObjectID, f.ETag, f.StartAt, f.EndAt, now); ok {
			applied++
		}
	}
	gen.AppliedPageKeys[pageKey] = true
	return applied
}

// CompleteFullRefresh publishes the terminal syncToken and prunes absent confirmed-only
// bindings ONLY after all pages succeeded—preserving any binding with pending local edits (CAL-014).
func (r *Reconciler) CompleteFullRefresh(gen *RefreshGeneration, newSyncToken string) (pruned int, syncToken string, err error) {
	if len(gen.AppliedPageKeys) == 0 {
		return 0, "", domain.NewError(domain.ErrCoverageIncomplete, "cannot complete refresh generation with zero applied pages")
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	prefix := gen.AccountID + "|" + gen.CalendarID + "|"
	for k, b := range r.bindings {
		if len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			if !gen.SeenObjectIDs[b.ProviderObjectID] {
				// Preserve pending/admitted/unknown local edits across rebuild (CAL-014)
				if b.OperationState == EffectQueued || b.OperationState == EffectAdmitted || b.OperationState == EffectUnknown {
					continue
				}
				delete(r.bindings, k)
				pruned++
			}
		}
	}
	gen.Completed = true
	return pruned, newSyncToken, nil
}

// HandleAmbiguousReadFailure enforces CAL-015 / CAL-A09: a generic 404 or 403 read
// failure under uncertain/changed permissions MUST NOT be translated into a confirmed deletion!
func (r *Reconciler) HandleAmbiguousReadFailure(acct, cal, obj string, httpStatus int, permissionVerified bool) (deleted bool, status string) {
	if (httpStatus == 404 || httpStatus == 403) && !permissionVerified {
		return false, "coverage_uncertain_preserved"
	}
	if httpStatus == 410 && permissionVerified {
		r.RecordTombstone(acct, cal, obj)
		return true, "confirmed_deleted_410"
	}
	return false, fmt.Sprintf("retained_http_%d", httpStatus)
}

// AttendeeRSVP records the user's own attendee response without requiring or inventing
// a personal/medical reason on decline, while refusing unauthorized organizer time moves (CAL-007, CAL-008, PRV-006).
type AttendeeRSVP struct {
	ObjectID string `json:"object_id"`
	Status   string `json:"status"` // "accepted" | "tentative" | "declined"
	Comment  string `json:"comment,omitempty"`
}

func ValidateAttendeeRSVP(status string, organizerSelf bool, attemptingTimeEdit bool) (AttendeeRSVP, error) {
	if attemptingTimeEdit && !organizerSelf {
		return AttendeeRSVP{}, domain.NewError(domain.ErrAuthorityDenied, "foreign-organizer event cannot have its time moved; only your attendee response or private blocks can change (CAL-007)")
	}
	switch status {
	case "accepted", "tentative", "declined":
		// PRV-006 / CAL-008: Never invent a personal justification on decline!
		return AttendeeRSVP{Status: status, Comment: ""}, nil
	default:
		return AttendeeRSVP{}, domain.NewFieldError(domain.ErrInvalidInput, "status", "attendee status must be accepted, tentative, or declined")
	}
}

// PlanOperationOutcome tracks one external provider mutation inside a multi-event plan (CAL-013).
type PlanOperationOutcome struct {
	OperationID string      `json:"operation_id"`
	ObjectID    string      `json:"object_id"`
	State       EffectState `json:"state"`
	ErrorDetail string      `json:"error_detail,omitempty"`
}

// MultiOpPlanReport exposes partial provider application honestly without whole-plan replay (CAL-013, ARC-004).
type MultiOpPlanReport struct {
	Outcomes           []PlanOperationOutcome `json:"outcomes"`
	PartialApplication bool                   `json:"partial_application"`
	RetryableOpIDs     []string               `json:"retryable_op_ids"`
}

func SummarizeMultiOpOutcomes(outcomes []PlanOperationOutcome) MultiOpPlanReport {
	confirmed := 0
	nonConfirmed := 0
	retryable := make([]string, 0)
	for _, o := range outcomes {
		if o.State == EffectConfirmed {
			confirmed++
		} else {
			nonConfirmed++
			if o.State == EffectFailed {
				retryable = append(retryable, o.OperationID)
			}
		}
	}
	return MultiOpPlanReport{
		Outcomes:           outcomes,
		PartialApplication: confirmed > 0 && nonConfirmed > 0,
		RetryableOpIDs:     retryable,
	}
}
