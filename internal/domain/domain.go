// Package domain defines canonical aggregate identities, states, invariants,
// and deterministic transitions for Agenda (DOM-001..DOM-016, PROD-001..PROD-018).
package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxSafeRevision is the IEEE-754 exact integer ceiling required by DOM-002 and API-002.
const MaxSafeRevision int64 = 9007199254740991

// MaxTitleRunes bounds task, goal, and event titles to 1..1000 Unicode scalar values (DOM-003).
const MaxTitleRunes = 1000

// ErrorCode classifies domain and protocol refusals with stable machine codes (API-010).
type ErrorCode string

const (
	ErrInvalidEnvelope        ErrorCode = "invalid_envelope"
	ErrUnsupportedVersion     ErrorCode = "unsupported_version"
	ErrUnsupportedOperation   ErrorCode = "unsupported_operation"
	ErrInvalidInput           ErrorCode = "invalid_input"
	ErrInvalidLocalTime       ErrorCode = "invalid_local_time"
	ErrResourceLimit          ErrorCode = "resource_limit"
	ErrUnauthenticated        ErrorCode = "unauthenticated"
	ErrAuthorityDenied        ErrorCode = "authority_denied"
	ErrEpochRetired           ErrorCode = "epoch_retired"
	ErrNotFound               ErrorCode = "not_found"
	ErrAlreadyExists          ErrorCode = "already_exists"
	ErrStateConflict          ErrorCode = "state_conflict"
	ErrRevisionExhausted      ErrorCode = "revision_exhausted"
	ErrRevisionConflict       ErrorCode = "revision_conflict"
	ErrSourceStale            ErrorCode = "source_stale"
	ErrCoverageIncomplete     ErrorCode = "coverage_incomplete"
	ErrIdempotencyConflict    ErrorCode = "idempotency_conflict"
	ErrStorageUnavailable     ErrorCode = "storage_unavailable"
	ErrOwnerUnavailable       ErrorCode = "owner_unavailable"
	ErrDependencyUnavailable  ErrorCode = "dependency_unavailable"
	ErrProviderConflict       ErrorCode = "provider_conflict"
	ErrProviderDenied         ErrorCode = "provider_denied"
	ErrExternalOutcomeUnknown ErrorCode = "external_outcome_unknown"
)

// DomainError carries a typed protocol error code and plain-English explanation (UX-015).
type DomainError struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
	Field   string    `json:"field,omitempty"`
}

func (e *DomainError) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("%s (%s): %s", e.Code, e.Field, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// NewError constructs a typed DomainError.
func NewError(code ErrorCode, msg string) *DomainError {
	return &DomainError{Code: code, Message: msg}
}

// NewFieldError constructs a typed DomainError tied to a specific input field.
func NewFieldError(code ErrorCode, field, msg string) *DomainError {
	return &DomainError{Code: code, Field: field, Message: msg}
}

// CodeOf extracts the ErrorCode from an error, defaulting to ErrInvalidInput.
func CodeOf(err error) ErrorCode {
	var de *DomainError
	if errors.As(err, &de) {
		return de.Code
	}
	return ErrInvalidInput
}

// IsUnicodeWhiteSpace checks the exact Unicode White_Space code-point set
// fixed by command.schema.json (DOM-003, API-015), avoiding runtime locale predicates.
func IsUnicodeWhiteSpace(r rune) bool {
	switch {
	case r >= 0x0009 && r <= 0x000D:
		return true
	case r == 0x0020 || r == 0x0085 || r == 0x00A0 || r == 0x1680:
		return true
	case r >= 0x2000 && r <= 0x200A:
		return true
	case r == 0x2028 || r == 0x2029 || r == 0x202F || r == 0x205F || r == 0x3000:
		return true
	default:
		return false
	}
}

// ValidateTitle enforces 1..1000 valid UTF-8 Unicode scalar values with at least
// one character outside Unicode White_Space, preserving user text verbatim (DOM-003).
func ValidateTitle(title string) error {
	if !utf8.ValidString(title) {
		return NewFieldError(ErrInvalidInput, "title", "title contains invalid UTF-8 bytes")
	}
	count := 0
	hasNonWS := false
	for _, r := range title {
		if r == utf8.RuneError && !strings.ContainsRune(title, '\uFFFD') {
			return NewFieldError(ErrInvalidInput, "title", "title contains invalid Unicode scalar")
		}
		count++
		if count > MaxTitleRunes {
			return NewFieldError(ErrInvalidInput, "title", "title exceeds 1000 Unicode characters")
		}
		if !IsUnicodeWhiteSpace(r) {
			hasNonWS = true
		}
	}
	if count == 0 || !hasNonWS {
		return NewFieldError(ErrInvalidInput, "title", "title must include visible non-whitespace text")
	}
	return nil
}

// NextRevision advances an aggregate revision or fails explicitly at ceiling (DOM-002).
func NextRevision(current int64) (int64, error) {
	if current < 0 {
		return 0, NewError(ErrInvalidInput, "revision cannot be negative")
	}
	if current >= MaxSafeRevision {
		return 0, NewError(ErrRevisionExhausted, "aggregate revision reached safe integer limit")
	}
	return current + 1, nil
}

// AckFact names the distinct acknowledgement boundaries required by DOM-011 and PROD-012.
type AckFact string

const (
	AckSavedOnDevice       AckFact = "saved_on_device"
	AckAcceptedByOwner     AckFact = "accepted_by_owner"
	AckInstalledOnDevice   AckFact = "installed_on_delivery_device"
	AckConfirmedByProvider AckFact = "confirmed_by_provider"
)

// TaskState enumerates the seven canonical task states (DOM-003, DOM-004).
type TaskState string

const (
	TaskInbox   TaskState = "inbox"
	TaskReady   TaskState = "ready"
	TaskActive  TaskState = "active"
	TaskPaused  TaskState = "paused"
	TaskBlocked TaskState = "blocked"
	TaskDone    TaskState = "done"
	TaskDropped TaskState = "dropped"
)

func (s TaskState) IsTerminal() bool {
	return s == TaskDone || s == TaskDropped
}

func (s TaskState) IsValid() bool {
	switch s {
	case TaskInbox, TaskReady, TaskActive, TaskPaused, TaskBlocked, TaskDone, TaskDropped:
		return true
	default:
		return false
	}
}

// InvolvementMode implements PROD-018 requested involvement without quizzes or locks.
type InvolvementMode string

const (
	InvolvementHint           InvolvementMode = "hint"
	InvolvementCritique       InvolvementMode = "critique"
	InvolvementGuidedPractice InvolvementMode = "guided_practice"
	InvolvementDraft          InvolvementMode = "finished_artifact"
)

func (m InvolvementMode) IsValid() bool {
	switch m {
	case InvolvementHint, InvolvementCritique, InvolvementGuidedPractice, InvolvementDraft:
		return true
	default:
		return false
	}
}

// ChecklistItem represents one concrete sub-step on a task.
type ChecklistItem struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Done bool   `json:"done"`
}

// DeadlineValue preserves date-only versus explicit timed deadlines without inventing 23:59 (DOM-003, CAL-002).
type DeadlineValue struct {
	Kind    string `json:"kind"`              // "date" | "instant" | "zoned"
	Date    string `json:"date,omitempty"`    // YYYY-MM-DD
	Instant string `json:"instant,omitempty"` // RFC3339 UTC
	Local   string `json:"local,omitempty"`   // YYYY-MM-DDTHH:MM
	Zone    string `json:"zone,omitempty"`    // IANA zone
}

// Task is the canonical task aggregate owned by the Go host (DOM-003).
type Task struct {
	ID                string          `json:"id"`
	Revision          int64           `json:"revision"`
	Title             string          `json:"title"`
	State             TaskState       `json:"state"`
	CreationReceiptID string          `json:"creation_receipt_id"`
	CompletionReceipt string          `json:"completion_receipt_id,omitempty"`
	NextAction        string          `json:"next_action,omitempty"`
	Notes             string          `json:"notes,omitempty"`
	Checklist         []ChecklistItem `json:"checklist,omitempty"`
	Deadline          *DeadlineValue  `json:"deadline,omitempty"`
	MinMinutes        int             `json:"min_minutes,omitempty"`
	MaxMinutes        int             `json:"max_minutes,omitempty"`
	ContextTag        string          `json:"context,omitempty"`
	ProjectID         string          `json:"project_id,omitempty"`
	GoalID            string          `json:"goal_id,omitempty"`
	Dependencies      []string        `json:"dependencies,omitempty"`
	SeriesID          string          `json:"series_id,omitempty"`
	OccurrenceKey     string          `json:"occurrence_key,omitempty"`
	Archived          bool            `json:"archived"`
	PriorTerminal     TaskState       `json:"prior_terminal_state,omitempty"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
}

// TaskTransitionOp identifies a named state transition on a Task (DOM-004).
type TaskTransitionOp string

const (
	OpTaskSetReady TaskTransitionOp = "task.ready"
	OpTaskStart    TaskTransitionOp = "task.start"
	OpTaskPause    TaskTransitionOp = "task.pause"
	OpTaskBlock    TaskTransitionOp = "task.block"
	OpTaskComplete TaskTransitionOp = "task.complete"
	OpTaskDrop     TaskTransitionOp = "task.drop"
	OpTaskRestore  TaskTransitionOp = "task.restore"
)

// ApplyTransition validates and applies a DOM-004 state transition.
// Starting a task NEVER implicitly starts a focus timer or monitoring (DOM-004, PROD-013).
func (t *Task) ApplyTransition(op TaskTransitionOp, receiptID string, now time.Time) error {
	var next TaskState
	switch op {
	case OpTaskSetReady:
		if t.State != TaskInbox && t.State != TaskPaused && t.State != TaskBlocked {
			return NewError(ErrStateConflict, fmt.Sprintf("cannot mark task ready from %s", t.State))
		}
		next = TaskReady
	case OpTaskStart:
		if t.State != TaskInbox && t.State != TaskReady && t.State != TaskPaused && t.State != TaskBlocked {
			return NewError(ErrStateConflict, fmt.Sprintf("cannot start task from %s", t.State))
		}
		next = TaskActive
	case OpTaskPause:
		if t.State != TaskActive {
			return NewError(ErrStateConflict, fmt.Sprintf("only active tasks can be paused (current: %s)", t.State))
		}
		next = TaskPaused
	case OpTaskBlock:
		if t.State.IsTerminal() {
			return NewError(ErrStateConflict, fmt.Sprintf("cannot block terminal task in %s", t.State))
		}
		next = TaskBlocked
	case OpTaskComplete:
		if t.State.IsTerminal() {
			return NewError(ErrStateConflict, fmt.Sprintf("task is already terminal (%s)", t.State))
		}
		next = TaskDone
		t.CompletionReceipt = receiptID
	case OpTaskDrop:
		if t.State.IsTerminal() {
			return NewError(ErrStateConflict, fmt.Sprintf("task is already terminal (%s)", t.State))
		}
		next = TaskDropped
	case OpTaskRestore:
		if !t.State.IsTerminal() {
			return NewError(ErrStateConflict, fmt.Sprintf("restore applies only to done or dropped tasks (current: %s)", t.State))
		}
		t.PriorTerminal = t.State
		next = TaskReady
	default:
		return NewError(ErrUnsupportedOperation, fmt.Sprintf("unknown task transition %s", op))
	}
	rev, err := NextRevision(t.Revision)
	if err != nil {
		return err
	}
	t.State = next
	t.Revision = rev
	t.UpdatedAt = now.UTC()
	return nil
}

// MissedInstancePolicy governs missed recurring task occurrences (DOM-005).
type MissedInstancePolicy string

const (
	MissedRetain      MissedInstancePolicy = "retain"
	MissedSkip        MissedInstancePolicy = "skip"
	MissedRollForward MissedInstancePolicy = "roll_forward"
)

// CadenceKind separates fixed calendar cadence from interval-after-completion (DOM-005).
type CadenceKind string

const (
	CadenceCalendar        CadenceKind = "calendar"
	CadenceAfterCompletion CadenceKind = "after_completion"
)

// TaskSeries defines a recurring task generator separate from its occurrences (DOM-005).
type TaskSeries struct {
	ID           string               `json:"id"`
	Revision     int64                `json:"revision"`
	Title        string               `json:"title"`
	Cadence      CadenceKind          `json:"cadence"`
	IntervalDays int                  `json:"interval_days"`
	AnchorDate   string               `json:"anchor_date"` // YYYY-MM-DD
	MissedPolicy MissedInstancePolicy `json:"missed_policy"`
	Active       bool                 `json:"active"`
}

// GoalState allows pausing or retiring an obsolete goal without a failure badge (PROD-008, DOM-015).
type GoalState string

const (
	GoalActive  GoalState = "active"
	GoalPaused  GoalState = "paused"
	GoalRetired GoalState = "retired"
	GoalMet     GoalState = "enough_reached"
)

// Goal chains direction -> desired outcome -> definition of enough -> review date (PROD-008).
type Goal struct {
	ID                 string    `json:"id"`
	Revision           int64     `json:"revision"`
	Title              string    `json:"title"`
	Direction          string    `json:"direction,omitempty"`
	DefinitionOfEnough string    `json:"definition_of_enough"`
	State              GoalState `json:"state"`
	ReviewDate         string    `json:"review_date,omitempty"` // YYYY-MM-DD, distinct from deadline
	UpdatedAt          time.Time `json:"updated_at"`
}

// BlockRole distinguishes task work reservations from linked human transitions (PROD-007, DOM-006).
type BlockRole string

const (
	BlockRoleWork        BlockRole = "work"
	BlockRolePreparation BlockRole = "preparation"
	BlockRoleTravel      BlockRole = "travel"
	BlockRoleTransition  BlockRole = "transition"
	BlockRoleRecovery    BlockRole = "recovery"
)

// TimeBlock is an Agenda-owned private time reservation. Removing or finishing a block
// never deletes or completes its linked task or cancels a meeting (PROD-005, DOM-006).
type TimeBlock struct {
	ID            string    `json:"id"`
	Revision      int64     `json:"revision"`
	Title         string    `json:"title"`
	Role          BlockRole `json:"role"`
	StartAt       string    `json:"start_at"` // RFC3339 or zoned ISO
	EndAt         string    `json:"end_at"`
	Zone          string    `json:"zone"`
	Flexible      bool      `json:"flexible"`
	Pinned        bool      `json:"pinned"`
	Protected     bool      `json:"protected"` // recovery / break blocks stay protected during replan
	TaskID        string    `json:"task_id,omitempty"`
	LinkedEventID string    `json:"linked_event_id,omitempty"`
	PrivateNotes  string    `json:"private_notes,omitempty"` // UX-011: never exported in shared Busy blocks
	UpdatedAt     time.Time `json:"updated_at"`
}

// EventSourceState distinguishes native and provider sync states (UX-004, CAL-009).
type EventSourceState string

const (
	EventNativeConfirmed  EventSourceState = "native_confirmed"
	EventProviderSynced   EventSourceState = "confirmed_by_provider"
	EventProviderPending  EventSourceState = "pending_provider"
	EventProviderStale    EventSourceState = "source_stale"
	EventProviderConflict EventSourceState = "provider_conflict"
)

// CalendarEvent represents a native or mirrored calendar commitment (PROD-005, CAL-001).
type CalendarEvent struct {
	ID               string           `json:"id"`
	Revision         int64            `json:"revision"`
	CalendarID       string           `json:"calendar_id"`
	Title            string           `json:"title"`
	AllDay           bool             `json:"all_day"`
	StartAt          string           `json:"start_at"`
	EndAt            string           `json:"end_at"`
	Zone             string           `json:"zone"`
	Location         string           `json:"location,omitempty"`
	PublicNotes      string           `json:"public_notes,omitempty"`
	PrivatePrepNotes string           `json:"private_prep_notes,omitempty"` // excluded from external shares (UX-011, PRV-006)
	Availability     string           `json:"availability"`                 // "busy" | "free" | "tentative"
	Visibility       string           `json:"visibility"`                   // "default" | "private" | "public"
	RecurrenceRule   string           `json:"recurrence_rule,omitempty"`
	SeriesID         string           `json:"series_id,omitempty"`
	OccurrenceKey    string           `json:"occurrence_key,omitempty"`
	OrganizerSelf    bool             `json:"organizer_self"`
	AttendeeStatus   string           `json:"attendee_status,omitempty"` // "accepted" | "tentative" | "declined"
	Source           string           `json:"source"`                    // "native" | "google_calendar"
	SourceState      EventSourceState `json:"source_state"`
	ProviderETag     string           `json:"provider_etag,omitempty"`
	DesiredStartAt   string           `json:"desired_start_at,omitempty"`
	DesiredEndAt     string           `json:"desired_end_at,omitempty"`
	Hidden           bool             `json:"hidden"`
	UpdatedAt        time.Time        `json:"updated_at"`
}

// PublicBusyShare returns a sanitized representation for sharing/export that strips
// private preparation, recovery, and support notes (UX-011, PRV-006).
func (e CalendarEvent) PublicBusyShare(genericBusyOnly bool) map[string]string {
	title := e.Title
	if genericBusyOnly || e.Visibility == "private" {
		title = "Busy"
	}
	out := map[string]string{
		"title":        title,
		"start_at":     e.StartAt,
		"end_at":       e.EndAt,
		"zone":         e.Zone,
		"availability": e.Availability,
	}
	if !genericBusyOnly && e.Visibility != "private" && e.Location != "" {
		out["location"] = e.Location
	}
	return out
}

// Checkpoint records an accepted resumption anchor when pausing or wrapping up (UX-007, DOM-015).
type Checkpoint struct {
	ID               string    `json:"id"`
	Revision         int64     `json:"revision"`
	TargetKind       string    `json:"target_kind"` // "task" | "artifact"
	TargetID         string    `json:"target_id"`
	AcceptedText     string    `json:"accepted_text"`
	ProposedText     string    `json:"proposed_text,omitempty"` // kept separate until user accepts
	NextConcreteAct  string    `json:"next_concrete_action,omitempty"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// Artifact stores durable research briefs, notes, and drafts usable even if the
// originating conversation is deleted (PROD-001, PROD-014).
type Artifact struct {
	ID                  string          `json:"id"`
	Revision            int64           `json:"revision"`
	Kind                string          `json:"kind"` // "brief" | "draft" | "note"
	Title               string          `json:"title"`
	Body                string          `json:"body"`
	Citations           []SourceRef     `json:"citations,omitempty"`
	UnresolvedQuestions []string        `json:"unresolved_questions,omitempty"`
	Assumptions         []string        `json:"assumptions,omitempty"`
	Involvement         InvolvementMode `json:"involvement"`
	SourceChanged       bool            `json:"source_changed"`
	OriginThreadID      string          `json:"origin_thread_id,omitempty"`
	UpdatedAt           time.Time       `json:"updated_at"`
}

// SourceRef links an artifact claim to an inspected source without fabricating missing evidence (PROD-014).
type SourceRef struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	URI         string `json:"uri,omitempty"`
	FreshnessAt string `json:"freshness_at"`
	Status      string `json:"status"` // "admitted" | "unavailable"
}

// MemoryFact stores explicitly supplied or accepted facts—never model diagnoses or
// motivation claims inferred from missed tasks (PRV-002, PRV-003).
type MemoryFact struct {
	ID        string    `json:"id"`
	Revision  int64     `json:"revision"`
	Statement string    `json:"statement"`
	Source    string    `json:"source"`
	Purpose   string    `json:"purpose"`
	Accepted  bool      `json:"accepted"` // false = model hypothesis only
	Forgotten bool      `json:"forgotten"`
	UpdatedAt time.Time `json:"updated_at"`
}

// RejectedPriority records a user's explicit correction so replanning does not
// silently reinstate a rejected priority (PROD-017, PROD-A11).
type RejectedPriority struct {
	ID     string    `json:"id,omitempty"`
	Scope  string    `json:"scope"`
	ItemID string    `json:"item_id"`
	Reason string    `json:"reason,omitempty"`
	At     time.Time `json:"at"`
}

// ValidateDependencyAcyclic checks that adding edges for taskID introduces no
// self-edge or cycle across native task dependencies (DOM-008).
func ValidateDependencyAcyclic(taskID string, newDeps []string, existing map[string][]string) error {
	seen := make(map[string]struct{}, len(newDeps))
	cleaned := make([]string, 0, len(newDeps))
	for _, dep := range newDeps {
		dep = strings.TrimSpace(dep)
		if dep == "" {
			continue
		}
		if dep == taskID {
			return NewFieldError(ErrInvalidInput, "dependencies", "task cannot depend on itself")
		}
		if _, dup := seen[dep]; !dup {
			seen[dep] = struct{}{}
			cleaned = append(cleaned, dep)
		}
	}

	visited := make(map[string]bool)
	var reachesTarget func(curr string) bool
	reachesTarget = func(curr string) bool {
		if curr == taskID {
			return true
		}
		if visited[curr] {
			return false
		}
		visited[curr] = true
		for _, nxt := range existing[curr] {
			if reachesTarget(nxt) {
				return true
			}
		}
		return false
	}
	for _, dep := range cleaned {
		if reachesTarget(dep) {
			return NewFieldError(ErrStateConflict, "dependencies", "dependency would create a scheduling cycle")
		}
	}
	return nil
}
