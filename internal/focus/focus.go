// Package focus implements device-owned Mindful sessions, monotonic elapsed
// clocks, immediate restrictive suppression fences on Stop races, and zero
// passive surveillance or escalation (MND-001..MND-018, API-011, API-015, NOT-008).
package focus

import (
	"fmt"
	"sync"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

// SessionState enumerates the Mindful session lifecycle (MND-007).
type SessionState string

const (
	StateRunning     SessionState = "running"
	StatePaused      SessionState = "paused"
	StateInterrupted SessionState = "interrupted"
	StateStopped     SessionState = "stopped"
	StateExpired     SessionState = "expired"
)

func (s SessionState) IsTerminal() bool {
	return s == StateStopped || s == StateExpired
}

// CueStatus tracks each finite chosen boundary cue without revival (MND-008).
type CueStatus string

const (
	CuePending    CueStatus = "pending"
	CueAdmitted   CueStatus = "admitted"
	CueSuppressed CueStatus = "suppressed"
	CueExpired    CueStatus = "expired"
	CueDismissed  CueStatus = "dismissed"
)

// Cue represents one user-chosen elapsed-duration check-in boundary (MND-008, MND-009).
type Cue struct {
	ID            string    `json:"id"`
	OffsetSeconds int       `json:"offset_seconds"`
	Status        CueStatus `json:"status"`
	WhyNow        string    `json:"why_now"`
}

// Session is owned exclusively by its initiating device (ARC-002, MND-003).
type Session struct {
	ID                 string       `json:"id"`
	Revision           int64        `json:"revision"`
	OwnerDeviceID      string       `json:"owner_device_id"`
	BootID             string       `json:"boot_id"`
	State              SessionState `json:"state"`
	DurationSeconds    int          `json:"duration_seconds"`
	AccumulatedSeconds int          `json:"accumulated_seconds"`
	SegmentAnchorMono  int64        `json:"segment_anchor_mono_ns"`
	PolicyValidUntil   time.Time    `json:"policy_valid_until"`
	Cues               []Cue        `json:"cues"`
	SuppressionFenced  bool         `json:"suppression_fenced"`
	LinkedTaskID       string       `json:"linked_task_id,omitempty"`
	StartedAt          time.Time    `json:"started_at"`
	UpdatedAt          time.Time    `json:"updated_at"`
}

// MonotonicClock abstracts a suspend-inclusive monotonic clock within one boot
// so elapsed duration never stretches or shrinks from wall-clock jumps (MND-005).
type MonotonicClock interface {
	NowWall() time.Time
	NowMonoNano() int64
	BootID() string
}

type systemClock struct {
	bootID string
	base   time.Time
}

// NewSystemClock creates a monotonic clock anchored to the current process boot.
func NewSystemClock(bootID string) MonotonicClock {
	if bootID == "" {
		bootID = "local-boot-1"
	}
	return &systemClock{bootID: bootID, base: time.Now()}
}

func (c *systemClock) NowWall() time.Time  { return time.Now().UTC() }
func (c *systemClock) NowMonoNano() int64  { return time.Since(c.base).Nanoseconds() }
func (c *systemClock) BootID() string      { return c.bootID }

// Manager enforces one active session per initiating device and serializes cue
// admission with local suppression fences (MND-003, NOT-006, NOT-008).
type Manager struct {
	mu                sync.Mutex
	deviceID          string
	clock             MonotonicClock
	sessions          map[string]*Session
	activeID          string
	suppressionFences map[string]bool // durable sessionID -> fenced immediately before revision checks
}

// NewManager creates a device-scoped Mindful focus manager.
func NewManager(deviceID string, clock MonotonicClock) *Manager {
	if clock == nil {
		clock = NewSystemClock("boot-default")
	}
	return &Manager{
		deviceID:          deviceID,
		clock:             clock,
		sessions:          make(map[string]*Session),
		suppressionFences: make(map[string]bool),
	}
}

// Start creates a running session at revision 0 if no active session exists on this device (MND-002..MND-004).
func (m *Manager) Start(id string, durationSec int, cueOffsets []int, validity time.Duration, linkedTaskID string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.sessions[id]; exists {
		return nil, domain.NewError(domain.ErrAlreadyExists, "focus session ID already used")
	}
	if m.activeID != "" {
		if cur, ok := m.sessions[m.activeID]; ok && !cur.State.IsTerminal() {
			return nil, domain.NewError(domain.ErrStateConflict, "an active focus session already exists on this device")
		}
	}
	if durationSec < 1 || durationSec > 86400 {
		return nil, domain.NewFieldError(domain.ErrInvalidInput, "duration_seconds", "duration must be 1..86400 seconds")
	}
	if len(cueOffsets) > 16 {
		return nil, domain.NewFieldError(domain.ErrInvalidInput, "cue_offsets_seconds", "at most 16 cues permitted")
	}
	prev := 0
	cues := make([]Cue, 0, len(cueOffsets))
	for i, off := range cueOffsets {
		if off <= prev || off > durationSec {
			return nil, domain.NewFieldError(domain.ErrInvalidInput, "cue_offsets_seconds", "cues must be strictly increasing and <= duration")
		}
		if validity > 0 && time.Duration(off)*time.Second > validity {
			return nil, domain.NewFieldError(domain.ErrInvalidInput, "cue_offsets_seconds", "cue exceeds policy validity boundary")
		}
		prev = off
		cues = append(cues, Cue{
			ID:            fmt.Sprintf("%s:cue:%d", id, i+1),
			OffsetSeconds: off,
			Status:        CuePending,
			WhyNow:        fmt.Sprintf("Chosen %dm session check-in boundary reached (observed elapsed time; continuing is completely fine).", off/60),
		})
	}

	now := m.clock.NowWall()
	if validity <= 0 {
		validity = 24 * time.Hour
	}
	sess := &Session{
		ID:                 id,
		Revision:           0,
		OwnerDeviceID:      m.deviceID,
		BootID:             m.clock.BootID(),
		State:              StateRunning,
		DurationSeconds:    durationSec,
		AccumulatedSeconds: 0,
		SegmentAnchorMono:  m.clock.NowMonoNano(),
		PolicyValidUntil:   now.Add(validity),
		Cues:               cues,
		SuppressionFenced:  m.suppressionFences[id],
		LinkedTaskID:       linkedTaskID,
		StartedAt:          now,
		UpdatedAt:          now,
	}
	m.sessions[id] = sess
	m.activeID = id
	return cloneSession(sess), nil
}

// LocalStop installs the idempotent restrictive suppression fence FIRST—before
// checking expectedRevision—so even a stale revision conflict permanently blocks
// subsequent cue admissions on this session (API-011, API-015, NOT-008, MND-012).
func (m *Manager) LocalStop(id string, expectedRevision int64) (*Session, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	sess, ok := m.sessions[id]
	if !ok {
		return nil, false, domain.NewError(domain.ErrNotFound, "focus session not found")
	}
	if sess.OwnerDeviceID != m.deviceID {
		return nil, false, domain.NewError(domain.ErrAuthorityDenied, "remote device cannot claim immediate local stop")
	}

	// Step 1: Commit local restrictive suppression fence unconditionally before revision check.
	m.suppressionFences[id] = true
	sess.SuppressionFenced = true
	for i := range sess.Cues {
		if sess.Cues[i].Status == CuePending {
			sess.Cues[i].Status = CueSuppressed
		}
	}

	// Step 2: Check aggregate revision precondition.
	if sess.Revision != expectedRevision {
		return cloneSession(sess), true, domain.NewError(domain.ErrRevisionConflict,
			"cues suppressed locally immediately; session aggregate stop awaits current revision reconciliation")
	}

	// Harmless no-op if already terminal at expected revision (API-015).
	if sess.State.IsTerminal() {
		return cloneSession(sess), true, nil
	}

	m.accumulateLocked(sess)
	rev, err := domain.NextRevision(sess.Revision)
	if err != nil {
		return nil, true, err
	}
	sess.State = StateStopped
	sess.Revision = rev
	sess.UpdatedAt = m.clock.NowWall()
	if m.activeID == id {
		m.activeID = ""
	}
	return cloneSession(sess), true, nil
}

// Pause suspends elapsed accumulation and pending optional cues (MND-007).
func (m *Manager) Pause(id string, expectedRevision int64) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	sess, ok := m.sessions[id]
	if !ok {
		return nil, domain.NewError(domain.ErrNotFound, "focus session not found")
	}
	if sess.Revision != expectedRevision {
		return nil, domain.NewError(domain.ErrRevisionConflict, "stale focus session revision")
	}
	if sess.State != StateRunning {
		return nil, domain.NewError(domain.ErrStateConflict, "only running focus sessions can be paused")
	}
	m.accumulateLocked(sess)
	rev, err := domain.NextRevision(sess.Revision)
	if err != nil {
		return nil, err
	}
	sess.State = StatePaused
	sess.Revision = rev
	sess.UpdatedAt = m.clock.NowWall()
	return cloneSession(sess), nil
}

// Resume restarts elapsed accumulation from a fresh monotonic anchor without
// counting paused or reboot-interrupted time as focus (MND-005, MND-007).
func (m *Manager) Resume(id string, expectedRevision int64) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	sess, ok := m.sessions[id]
	if !ok {
		return nil, domain.NewError(domain.ErrNotFound, "focus session not found")
	}
	if sess.Revision != expectedRevision {
		return nil, domain.NewError(domain.ErrRevisionConflict, "stale focus session revision")
	}
	if sess.State != StatePaused && sess.State != StateInterrupted {
		return nil, domain.NewError(domain.ErrStateConflict, "resume applies only to paused or interrupted sessions")
	}
	now := m.clock.NowWall()
	if !now.Before(sess.PolicyValidUntil) {
		sess.State = StateExpired
		return nil, domain.NewError(domain.ErrStateConflict, "focus session policy validity has expired")
	}
	rev, err := domain.NextRevision(sess.Revision)
	if err != nil {
		return nil, err
	}
	sess.BootID = m.clock.BootID()
	sess.SegmentAnchorMono = m.clock.NowMonoNano()
	sess.State = StateRunning
	sess.Revision = rev
	sess.UpdatedAt = now
	return cloneSession(sess), nil
}

// Extend adds a chosen boundary without reviving terminal cues (MND-008).
func (m *Manager) Extend(id string, expectedRevision int64, extraSeconds int) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	sess, ok := m.sessions[id]
	if !ok {
		return nil, domain.NewError(domain.ErrNotFound, "focus session not found")
	}
	if sess.Revision != expectedRevision {
		return nil, domain.NewError(domain.ErrRevisionConflict, "stale focus session revision")
	}
	if sess.State.IsTerminal() {
		return nil, domain.NewError(domain.ErrStateConflict, "cannot extend terminal session")
	}
	newDur := sess.DurationSeconds + extraSeconds
	if newDur > 86400 {
		return nil, domain.NewFieldError(domain.ErrInvalidInput, "extra_seconds", "extended duration exceeds 24h ceiling")
	}
	rev, err := domain.NextRevision(sess.Revision)
	if err != nil {
		return nil, err
	}
	sess.DurationSeconds = newDur
	sess.Revision = rev
	sess.UpdatedAt = m.clock.NowWall()
	return cloneSession(sess), nil
}

// EvaluateDueCues checks elapsed time, reboot continuity, policy expiry, and
// grace coalescing (at most ONE still-relevant cue admitted after sleep/wake,
// never a cue burst, and reaching duration never forces a stop — MND-006, MND-008).
func (m *Manager) EvaluateDueCues(id string, graceSeconds int) ([]Cue, *Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	sess, ok := m.sessions[id]
	if !ok {
		return nil, nil, domain.NewError(domain.ErrNotFound, "focus session not found")
	}

	// Reboot continuity check (MND-005, MND-007)
	if !sess.State.IsTerminal() && sess.BootID != m.clock.BootID() {
		sess.State = StateInterrupted
		sess.UpdatedAt = m.clock.NowWall()
		return nil, cloneSession(sess), nil
	}

	now := m.clock.NowWall()
	if !sess.State.IsTerminal() && !now.Before(sess.PolicyValidUntil) {
		sess.State = StateExpired
		for i := range sess.Cues {
			if sess.Cues[i].Status == CuePending {
				sess.Cues[i].Status = CueExpired
			}
		}
		if m.activeID == id {
			m.activeID = ""
		}
		return nil, cloneSession(sess), nil
	}

	if sess.State != StateRunning {
		return nil, cloneSession(sess), nil
	}

	elapsed := sess.AccumulatedSeconds + int((m.clock.NowMonoNano()-sess.SegmentAnchorMono)/int64(time.Second))
	if m.suppressionFences[id] || sess.SuppressionFenced {
		for i := range sess.Cues {
			if sess.Cues[i].Status == CuePending && sess.Cues[i].OffsetSeconds <= elapsed {
				sess.Cues[i].Status = CueSuppressed
			}
		}
		return nil, cloneSession(sess), nil
	}

	if graceSeconds <= 0 {
		graceSeconds = 300
	}
	dueIndices := make([]int, 0)
	for i := range sess.Cues {
		if sess.Cues[i].Status == CuePending && sess.Cues[i].OffsetSeconds <= elapsed {
			dueIndices = append(dueIndices, i)
		}
	}
	if len(dueIndices) == 0 {
		return nil, cloneSession(sess), nil
	}

	// Expire older missed cues and admit at most the latest still-within-grace cue (MND-008, MND-A07).
	admitted := make([]Cue, 0, 1)
	lastIdx := dueIndices[len(dueIndices)-1]
	for _, idx := range dueIndices[:len(dueIndices)-1] {
		sess.Cues[idx].Status = CueExpired
	}
	if elapsed-sess.Cues[lastIdx].OffsetSeconds <= graceSeconds {
		sess.Cues[lastIdx].Status = CueAdmitted
		admitted = append(admitted, sess.Cues[lastIdx])
	} else {
		sess.Cues[lastIdx].Status = CueExpired
	}
	return admitted, cloneSession(sess), nil
}

// Active returns a snapshot of the current active session on this device, if any.
func (m *Manager) Active() *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.activeID == "" {
		return nil
	}
	s, ok := m.sessions[m.activeID]
	if !ok {
		return nil
	}
	cp := cloneSession(s)
	if cp.State == StateRunning && cp.BootID == m.clock.BootID() {
		delta := int((m.clock.NowMonoNano() - cp.SegmentAnchorMono) / int64(time.Second))
		if delta > 0 {
			cp.AccumulatedSeconds += delta
		}
	}
	return cp
}

func (m *Manager) accumulateLocked(sess *Session) {
	if sess.State == StateRunning && sess.BootID == m.clock.BootID() {
		delta := int((m.clock.NowMonoNano() - sess.SegmentAnchorMono) / int64(time.Second))
		if delta > 0 {
			sess.AccumulatedSeconds += delta
		}
		sess.SegmentAnchorMono = m.clock.NowMonoNano()
	}
}

func cloneSession(s *Session) *Session {
	cp := *s
	cp.Cues = make([]Cue, len(s.Cues))
	copy(cp.Cues, s.Cues)
	return &cp
}
