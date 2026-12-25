// Package googlecalendar implements conditional ETag reconciliation, explicit
// external mutation state machines (queued -> admitted -> confirmed/failed/conflict/unknown),
// and generation-staged inbound sync that never resurrects tombstoned deletions
// (CAL-009..CAL-015).
package googlecalendar

import (
	"sync"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

// EffectState models the CAL-012 external operation state machine.
type EffectState string

const (
	EffectQueued     EffectState = "queued"
	EffectAdmitted   EffectState = "admitted"
	EffectConfirmed  EffectState = "confirmed"
	EffectFailed     EffectState = "failed"
	EffectConflict   EffectState = "conflict"
	EffectUnknown    EffectState = "unknown"
	EffectCanceled   EffectState = "canceled"
	EffectExpired    EffectState = "expired"
	EffectSuperseded EffectState = "superseded"
)

func (s EffectState) IsTerminal() bool {
	switch s {
	case EffectConfirmed, EffectConflict, EffectCanceled, EffectExpired, EffectSuperseded:
		return true
	default:
		return false
	}
}

// Binding stores separate confirmed, base, and desired state per CAL-009.
type Binding struct {
	AccountID         string      `json:"account_id"`
	CalendarID        string      `json:"calendar_id"`
	ProviderObjectID  string      `json:"provider_object_id"`
	ConfirmedETag     string      `json:"confirmed_etag"`
	ConfirmedStartAt  string      `json:"confirmed_start_at"`
	ConfirmedEndAt    string      `json:"confirmed_end_at"`
	ObservedAt        time.Time   `json:"observed_at"`
	BaseETag          string      `json:"base_etag,omitempty"`
	DesiredStartAt    string      `json:"desired_start_at,omitempty"`
	DesiredEndAt      string      `json:"desired_end_at,omitempty"`
	OperationID       string      `json:"operation_id,omitempty"`
	OperationState    EffectState `json:"operation_state,omitempty"`
}

// Reconciler enforces conditional If-Match writes, prevents blind duplicate creates
// on unknown network outcomes, and honors deletion tombstones across stale sync pages.
type Reconciler struct {
	mu         sync.Mutex
	bindings   map[string]*Binding
	tombstones map[string]bool
}

func NewReconciler() *Reconciler {
	return &Reconciler{
		bindings:   make(map[string]*Binding),
		tombstones: make(map[string]bool),
	}
}

func keyFor(acct, cal, obj string) string {
	return acct + "|" + cal + "|" + obj
}

// MirrorConfirmed ingests an inbound provider event page while blocking resurrection
// of deleted records (CAL-014, CAL-015).
func (r *Reconciler) MirrorConfirmed(acct, cal, obj, etag, startAt, endAt string, now time.Time) (*Binding, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	k := keyFor(acct, cal, obj)
	if r.tombstones[k] {
		return nil, false // Anti-resurrection fence (CAL-015)
	}
	b, exists := r.bindings[k]
	if !exists {
		b = &Binding{
			AccountID:        acct,
			CalendarID:       cal,
			ProviderObjectID: obj,
		}
		r.bindings[k] = b
	}
	b.ConfirmedETag = etag
	b.ConfirmedStartAt = startAt
	b.ConfirmedEndAt = endAt
	b.ObservedAt = now.UTC()
	cp := *b
	return &cp, true
}

// QueueTimeMove stages a desired time change against the current base ETag
// without overwriting ConfirmedStartAt/ConfirmedEndAt before provider confirmation (CAL-009).
func (r *Reconciler) QueueTimeMove(acct, cal, obj, opID, desiredStart, desiredEnd string) (*Binding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	b, ok := r.bindings[keyFor(acct, cal, obj)]
	if !ok {
		return nil, domain.NewError(domain.ErrNotFound, "provider binding not found")
	}
	b.BaseETag = b.ConfirmedETag
	b.DesiredStartAt = desiredStart
	b.DesiredEndAt = desiredEnd
	b.OperationID = opID
	b.OperationState = EffectQueued
	cp := *b
	return &cp, nil
}

// AdmitAndApplyConditional simulates conditional If-Match execution:
// - If remoteETag != BaseETag -> terminal provider_conflict (never unconditional overwrite, CAL-010)
// - If responseLost -> unknown outcome (blocks blind duplicate resend, CAL-011, CAL-012)
// - Otherwise -> confirmed
func (r *Reconciler) AdmitAndApplyConditional(acct, cal, obj, remoteETag, newETagAfterWrite string, responseLost bool) (*Binding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	b, ok := r.bindings[keyFor(acct, cal, obj)]
	if !ok {
		return nil, domain.NewError(domain.ErrNotFound, "provider binding not found")
	}
	if b.OperationState == EffectUnknown {
		return nil, domain.NewError(domain.ErrExternalOutcomeUnknown, "operation outcome is unknown; reconcile before retrying")
	}
	if b.OperationState != EffectQueued {
		return nil, domain.NewError(domain.ErrStateConflict, "operation is not in queued state")
	}

	// Record admission before I/O (CAL-012)
	b.OperationState = EffectAdmitted

	if remoteETag != b.BaseETag {
		b.ConfirmedETag = remoteETag
		b.OperationState = EffectConflict
		cp := *b
		return &cp, domain.NewError(domain.ErrProviderConflict, "remote calendar event changed (If-Match ETag mismatch); retaining base, confirmed, and desired versions")
	}
	if responseLost {
		b.OperationState = EffectUnknown
		cp := *b
		return &cp, domain.NewError(domain.ErrExternalOutcomeUnknown, "provider response lost after admission; marked unknown for safe reconciliation")
	}

	b.ConfirmedStartAt = b.DesiredStartAt
	b.ConfirmedEndAt = b.DesiredEndAt
	b.ConfirmedETag = newETagAfterWrite
	b.DesiredStartAt = ""
	b.DesiredEndAt = ""
	b.OperationState = EffectConfirmed
	cp := *b
	return &cp, nil
}

// RecordTombstone installs an erasure/deletion fence so stale sync pages cannot
// resurrect a deleted record (CAL-015, PRV-017).
func (r *Reconciler) RecordTombstone(acct, cal, obj string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := keyFor(acct, cal, obj)
	r.tombstones[k] = true
	delete(r.bindings, k)
}
