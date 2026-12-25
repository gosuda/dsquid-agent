// Package notify implements deterministic, model-independent reminder admission,
// stable (rule_id, logical_slot_key) identities, quiet scopes (focus, optional, all),
// and generic lock-screen privacy defaults (NOT-001..NOT-016).
package notify

import (
	"fmt"
	"sync"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

// QuietScope distinguishes focus prompts, optional planning cues, and all reminders (NOT-010, UX-009).
type QuietScope string

const (
	QuietNone     QuietScope = "none"
	QuietFocus    QuietScope = "focus"
	QuietOptional QuietScope = "optional"
	QuietAll      QuietScope = "all"
)

// QuietPolicy states explicit scope, duration/expiry, and remote acknowledgement status (UX-009, NOT-010).
type QuietPolicy struct {
	Scope        QuietScope `json:"scope"`
	Until        *time.Time `json:"until,omitempty"` // nil with UntilResumed=true means explicit until-resumed
	UntilResumed bool       `json:"until_resumed"`
	RemoteStatus string     `json:"remote_status"` // "local_active" | "pending_remote_ack"
	Exceptions   []string   `json:"exceptions,omitempty"`
}

// OccurrenceState tracks deterministic reminder admission (NOT-005).
type OccurrenceState string

const (
	OccPlanned    OccurrenceState = "planned"
	OccReady      OccurrenceState = "ready"
	OccAdmitted   OccurrenceState = "admitted"
	OccSubmitted  OccurrenceState = "submitted"
	OccSuppressed OccurrenceState = "suppressed"
	OccExpired    OccurrenceState = "expired"
	OccCoalesced  OccurrenceState = "coalesced"
	OccFailed     OccurrenceState = "failed"
	OccUnknown    OccurrenceState = "unknown"
)

// RuleClass separates explicit appointments from focus boundaries and optional prompts (NOT-001).
type RuleClass string

const (
	ClassAppointment RuleClass = "appointment"
	ClassFocusCue    RuleClass = "focus_cue"
	ClassOptional    RuleClass = "optional_prompt"
)

// Occurrence represents one reminder delivery slot with stable identity (NOT-004).
type Occurrence struct {
	ID              string          `json:"id"`
	RuleID          string          `json:"rule_id"`
	LogicalSlotKey  string          `json:"logical_slot_key"`
	Class           RuleClass       `json:"class"`
	Authority       string          `json:"authority"` // "agenda_managed" | "provider_managed" | "disabled"
	LockScreenTitle string          `json:"lock_screen_title"`
	UnlockedBody    string          `json:"unlocked_body"`
	NotBefore       time.Time       `json:"not_before"`
	ExpiresAt       time.Time       `json:"expires_at"`
	State           OccurrenceState `json:"state"`
}

// Engine serializes reminder admission with local quiet and durable slot tombstones (NOT-006, NOT-013).
type Engine struct {
	mu          sync.Mutex
	quiet       QuietPolicy
	occurrences map[string]*Occurrence // key: ruleID + "|" + logicalSlotKey
	suppressed  map[string]bool        // durable logical suppression tombstones
}

func NewEngine() *Engine {
	return &Engine{
		quiet:       QuietPolicy{Scope: QuietNone, RemoteStatus: "local_active"},
		occurrences: make(map[string]*Occurrence),
		suppressed:  make(map[string]bool),
	}
}

// SetQuiet updates local quiet scope immediately while marking offline remote devices pending (UX-009).
func (e *Engine) SetQuiet(scope QuietScope, until *time.Time, untilResumed bool, remoteOnline bool) QuietPolicy {
	e.mu.Lock()
	defer e.mu.Unlock()
	status := "local_active"
	if !remoteOnline {
		status = "pending_remote_ack"
	}
	e.quiet = QuietPolicy{
		Scope:        scope,
		Until:        until,
		UntilResumed: untilResumed,
		RemoteStatus: status,
		Exceptions:   []string{"Explicitly starred emergency travel transitions"},
	}
	return e.quiet
}

// Quiet returns the active quiet policy.
func (e *Engine) Quiet() QuietPolicy {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.quiet
}

// SuppressSlot installs a durable logical tombstone that survives text edits or bundle refreshes (NOT-013).
func (e *Engine) SuppressSlot(ruleID, slotKey string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	k := slotMapKey(ruleID, slotKey)
	e.suppressed[k] = true
	if occ, ok := e.occurrences[k]; ok && occ.State != OccSubmitted && occ.State != OccAdmitted {
		occ.State = OccSuppressed
	}
}

// PlanSlot registers a reminder slot without creating parallel alerts for provider_managed rules (NOT-002, NOT-003).
func (e *Engine) PlanSlot(id, ruleID, slotKey string, class RuleClass, authority, unlockedBody string, notBefore, expiresAt time.Time) (*Occurrence, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if authority == "provider_managed" || authority == "disabled" {
		return nil, domain.NewError(domain.ErrAuthorityDenied, "provider-managed or disabled rule does not create a parallel local alert")
	}
	k := slotMapKey(ruleID, slotKey)
	if existing, ok := e.occurrences[k]; ok {
		cp := *existing
		return &cp, nil
	}
	state := OccPlanned
	if e.suppressed[k] {
		state = OccSuppressed
	}
	occ := &Occurrence{
		ID:              id,
		RuleID:          ruleID,
		LogicalSlotKey:  slotKey,
		Class:           class,
		Authority:       "agenda_managed",
		LockScreenTitle: "Agenda reminder", // Generic private lock-screen default (NOT-003, PRV-008)
		UnlockedBody:    unlockedBody,
		NotBefore:       notBefore.UTC(),
		ExpiresAt:       expiresAt.UTC(),
		State:           state,
	}
	e.occurrences[k] = occ
	cp := *occ
	return &cp, nil
}

// AdmitDue serializes timing, expiry, suppression tombstones, and quiet policy
// before admitting an occurrence for local transport (NOT-006, NOT-009, NOT-010).
func (e *Engine) AdmitDue(now time.Time) []Occurrence {
	e.mu.Lock()
	defer e.mu.Unlock()

	now = now.UTC()
	quietActive := e.isQuietActiveLocked(now)
	admitted := make([]Occurrence, 0)

	for k, occ := range e.occurrences {
		if occ.State != OccPlanned && occ.State != OccReady {
			continue
		}
		if e.suppressed[k] {
			occ.State = OccSuppressed
			continue
		}
		if !now.Before(occ.ExpiresAt) {
			occ.State = OccExpired
			continue
		}
		if now.Before(occ.NotBefore) {
			continue
		}
		if quietActive && e.blockedByQuietLocked(occ.Class) {
			occ.State = OccSuppressed
			continue
		}
		occ.State = OccAdmitted
		admitted = append(admitted, *occ)
	}
	return admitted
}

func (e *Engine) isQuietActiveLocked(now time.Time) bool {
	if e.quiet.Scope == QuietNone {
		return false
	}
	if e.quiet.UntilResumed {
		return true
	}
	if e.quiet.Until != nil && now.Before(*e.quiet.Until) {
		return true
	}
	return false
}

func (e *Engine) blockedByQuietLocked(c RuleClass) bool {
	switch e.quiet.Scope {
	case QuietAll:
		return true
	case QuietOptional:
		return c == ClassOptional || c == ClassFocusCue
	case QuietFocus:
		return c == ClassFocusCue
	default:
		return false
	}
}

func slotMapKey(ruleID, slotKey string) string {
	return fmt.Sprintf("%s|%s", ruleID, slotKey)
}
