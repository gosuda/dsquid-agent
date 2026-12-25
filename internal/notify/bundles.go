package notify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

// MaxBundleCoverageDays enforces the 7-day ceiling on paired-device schedule bundles (NOT-011).
const MaxBundleCoverageDays = 7

// ScheduleBundle carries finite, authenticated reminder schedule coverage to a
// paired delivery device such as an Android companion (NOT-011, NOT-012, M1).
type ScheduleBundle struct {
	BundleID        string       `json:"bundle_id"`
	OwnerDeviceID   string       `json:"owner_device_id"`
	OwnerEpoch      int64        `json:"owner_epoch"`
	BundleRevision  int64        `json:"bundle_revision"`
	PolicyRevision  int64        `json:"policy_revision"`
	IssuedAt        time.Time    `json:"issued_at"`
	ValidUntil      time.Time    `json:"valid_until"`
	ValiditySeconds int          `json:"validity_seconds"`
	Occurrences     []Occurrence `json:"occurrences"`
	Digest          string       `json:"digest"`
}

// DeviceInstallState distinguishes host intent from confirmed OS alarm installation (NOT-011, NOT-014).
type DeviceInstallState string

const (
	InstallPending   DeviceInstallState = "pending_install"
	InstallComplete  DeviceInstallState = "installed_complete"
	InstallPartial   DeviceInstallState = "installed_partial"
	InstallSuspended DeviceInstallState = "suspended_needs_renewal"
)

// DeviceCapabilityReport surfaces truthful Android/desktop alarm & permission state
// without equating force-stop, permission revocation, or process death (NOT-015).
type DeviceCapabilityReport struct {
	DeviceID               string             `json:"device_id"`
	NotificationPermission string             `json:"notification_permission"` // "granted" | "revoked"
	ExactAlarmCapability   string             `json:"exact_alarm_capability"`  // "supported_user_granted" | "inexact_only" | "unavailable"
	ProcessCondition       string             `json:"process_condition"`       // "healthy" | "ordinary_restart" | "force_stopped" | "uninstalled"
	InstallState           DeviceInstallState `json:"install_state"`
	CoverageValidUntil     string             `json:"coverage_valid_until,omitempty"`
	MedicalReliability     bool               `json:"medical_reliability"` // Always false: NOT-015 forbids medical-alarm promises
}

// SnoozeSlot updates an occurrence's next eligible NotBefore under its receipt
// without altering any task deadline, event time, or recurrence master (NOT-004).
func (e *Engine) SnoozeSlot(ruleID, slotKey string, newNotBefore time.Time) (*Occurrence, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	k := slotMapKey(ruleID, slotKey)
	occ, ok := e.occurrences[k]
	if !ok {
		return nil, domain.NewError(domain.ErrNotFound, "reminder slot not found")
	}
	if occ.State == OccSuppressed || occ.State == OccExpired || occ.State == OccCoalesced {
		return nil, domain.NewError(domain.ErrStateConflict, "cannot snooze terminal reminder occurrence")
	}
	if !newNotBefore.Before(occ.ExpiresAt) {
		return nil, domain.NewFieldError(domain.ErrInvalidInput, "not_before", "snooze target exceeds occurrence expiry window")
	}
	occ.NotBefore = newNotBefore.UTC()
	occ.State = OccPlanned
	cp := *occ
	return &cp, nil
}

// CoalesceFocusCueIntoTransition coalesces an overlapping optional Focus cue into
// an explicit appointment/transition reminder on the same owner without ever masking
// the appointment reminder (NOT-010, NOT-A07).
func (e *Engine) CoalesceFocusCueIntoTransition(focusRuleID, focusSlotKey, appointmentRuleID, appointmentSlotKey string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	fk := slotMapKey(focusRuleID, focusSlotKey)
	ak := slotMapKey(appointmentRuleID, appointmentSlotKey)
	fOcc, ok1 := e.occurrences[fk]
	aOcc, ok2 := e.occurrences[ak]
	if !ok1 || !ok2 {
		return domain.NewError(domain.ErrNotFound, "reminder occurrence missing for coalescing")
	}
	if fOcc.Class == ClassAppointment {
		return domain.NewError(domain.ErrStateConflict, "appointment reminder must never be masked by an optional check-in")
	}
	if aOcc.Class != ClassAppointment {
		return domain.NewError(domain.ErrInvalidInput, "target coalescing anchor must be an explicit appointment/transition reminder")
	}
	fOcc.State = OccCoalesced
	e.suppressed[fk] = true
	return nil
}

// IssueScheduleBundle creates a bounded (<= 7 days), HMAC-authenticated schedule
// bundle for an assigned delivery device (NOT-011).
func (e *Engine) IssueScheduleBundle(
	bundleID, ownerDeviceID string,
	ownerEpoch, bundleRev, policyRev int64,
	coverageDays int,
	hmacKey []byte,
	now time.Time,
) (*ScheduleBundle, error) {
	if coverageDays < 1 || coverageDays > MaxBundleCoverageDays {
		return nil, domain.NewFieldError(domain.ErrInvalidInput, "coverage_days", "initial bundle coverage must be 1..7 days (NOT-011)")
	}
	if len(hmacKey) < 16 {
		return nil, domain.NewError(domain.ErrAuthorityDenied, "bundle signing key must be >= 16 bytes")
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	now = now.UTC()
	validUntil := now.Add(time.Duration(coverageDays) * 24 * time.Hour)
	items := make([]Occurrence, 0)
	for k, occ := range e.occurrences {
		if e.suppressed[k] || occ.State == OccSuppressed || occ.State == OccExpired || occ.State == OccCoalesced {
			continue
		}
		if occ.NotBefore.Before(validUntil) && occ.ExpiresAt.After(now) {
			cp := *occ
			items = append(items, cp)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].RuleID != items[j].RuleID {
			return items[i].RuleID < items[j].RuleID
		}
		return items[i].LogicalSlotKey < items[j].LogicalSlotKey
	})

	bundle := &ScheduleBundle{
		BundleID:        bundleID,
		OwnerDeviceID:   ownerDeviceID,
		OwnerEpoch:      ownerEpoch,
		BundleRevision:  bundleRev,
		PolicyRevision:  policyRev,
		IssuedAt:        now,
		ValidUntil:      validUntil,
		ValiditySeconds: coverageDays * 86400,
		Occurrences:     items,
	}
	bundle.Digest = computeBundleDigest(hmacKey, bundle)
	return bundle, nil
}

// PairedDeviceBridge simulates the narrow first-party Android/companion delivery
// bridge verifying bundle digests, monotonic validity across clock jumps/reboots,
// partial OS registration, and durable local suppression tombstones (NOT-011..NOT-015, ARC-009).
type PairedDeviceBridge struct {
	mu                sync.Mutex
	deviceID          string
	hmacKey           []byte
	bootID            string
	acceptedRev       int64
	anchorMonoSec     int64
	validitySec       int
	installState      DeviceInstallState
	localSuppressed   map[string]bool
	installedSlots    map[string]Occurrence
	permissionGranted bool
}

func NewPairedDeviceBridge(deviceID string, hmacKey []byte, bootID string) *PairedDeviceBridge {
	return &PairedDeviceBridge{
		deviceID:          deviceID,
		hmacKey:           append([]byte(nil), hmacKey...),
		bootID:            bootID,
		installState:      InstallPending,
		localSuppressed:   make(map[string]bool),
		installedSlots:    make(map[string]Occurrence),
		permissionGranted: true,
	}
}

// AcceptBundle verifies sender HMAC, device ownership, and monotonic bundle revision,
// preserves newer local suppression tombstones, and records truthful OS install status (NOT-011, NOT-013).
func (b *PairedDeviceBridge) AcceptBundle(bundle *ScheduleBundle, currentMonoSec int64, failedSlotKeys map[string]bool) (DeviceInstallState, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if bundle.OwnerDeviceID != b.deviceID {
		return b.installState, domain.NewError(domain.ErrAuthorityDenied, "bundle owner_device_id mismatch")
	}
	expected := computeBundleDigest(b.hmacKey, bundle)
	if !hmac.Equal([]byte(expected), []byte(bundle.Digest)) {
		return b.installState, domain.NewError(domain.ErrUnauthenticated, "invalid schedule bundle digest")
	}
	if bundle.BundleRevision <= b.acceptedRev {
		return b.installState, domain.NewError(domain.ErrRevisionConflict, "stale schedule bundle revision rejected")
	}

	b.acceptedRev = bundle.BundleRevision
	b.anchorMonoSec = currentMonoSec
	b.validitySec = bundle.ValiditySeconds
	b.installedSlots = make(map[string]Occurrence, len(bundle.Occurrences))

	partialFailure := false
	for _, occ := range bundle.Occurrences {
		k := slotMapKey(occ.RuleID, occ.LogicalSlotKey)
		// NOT-013: Newer local suppression tombstones survive bundle refresh!
		if b.localSuppressed[k] {
			continue
		}
		if failedSlotKeys[k] || !b.permissionGranted {
			partialFailure = true
			continue
		}
		b.installedSlots[k] = occ
	}

	if partialFailure {
		b.installState = InstallPartial
	} else {
		b.installState = InstallComplete
	}
	return b.installState, nil
}

// SuppressLocally installs a durable logical tombstone immediately offline (NOT-013).
func (b *PairedDeviceBridge) SuppressLocally(ruleID, slotKey string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	k := slotMapKey(ruleID, slotKey)
	b.localSuppressed[k] = true
	delete(b.installedSlots, k)
}

// NotifyRebootOrClockDiscontinuity suspends unprovable bundle validity on reboot
// rather than risking overlapping ownership or backward-clock extension (NOT-012).
func (b *PairedDeviceBridge) NotifyRebootOrClockDiscontinuity(newBootID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if newBootID != b.bootID {
		b.bootID = newBootID
		b.installState = InstallSuspended
	}
}

// CheckCallbackAdmission rechecks current local suppression, permission, reboot
// suspension, and monotonic validity before firing an OS alarm callback (NOT-011, NOT-012).
func (b *PairedDeviceBridge) CheckCallbackAdmission(ruleID, slotKey string, currentMonoSec int64) (Occurrence, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.permissionGranted {
		return Occurrence{}, domain.NewError(domain.ErrAuthorityDenied, "OS notification permission revoked")
	}
	if b.installState == InstallSuspended {
		return Occurrence{}, domain.NewError(domain.ErrStateConflict, "bundle suspended after reboot/clock discontinuity; renewal required")
	}
	if int(currentMonoSec-b.anchorMonoSec) >= b.validitySec {
		return Occurrence{}, domain.NewError(domain.ErrStateConflict, "bundle monotonic validity expired")
	}
	k := slotMapKey(ruleID, slotKey)
	if b.localSuppressed[k] {
		return Occurrence{}, domain.NewError(domain.ErrStateConflict, "slot suppressed by durable local tombstone")
	}
	occ, ok := b.installedSlots[k]
	if !ok {
		return Occurrence{}, domain.NewError(domain.ErrNotFound, "callback references obsolete or uninstalled alarm")
	}
	return occ, nil
}

// CapabilityReport returns truthful device delivery capabilities (NOT-015).
func (b *PairedDeviceBridge) CapabilityReport(processCond string) DeviceCapabilityReport {
	b.mu.Lock()
	defer b.mu.Unlock()

	perm := "granted"
	if !b.permissionGranted {
		perm = "revoked"
	}
	if processCond == "" {
		processCond = "healthy"
	}
	return DeviceCapabilityReport{
		DeviceID:               b.deviceID,
		NotificationPermission: perm,
		ExactAlarmCapability:   "supported_user_granted",
		ProcessCondition:       processCond,
		InstallState:           b.installState,
		MedicalReliability:     false,
	}
}

func computeBundleDigest(key []byte, b *ScheduleBundle) string {
	mac := hmac.New(sha256.New, key)
	_, _ = fmt.Fprintf(mac, "%s|%s|%d|%d|%d|%d|%d|%d|%d",
		b.BundleID, b.OwnerDeviceID, b.OwnerEpoch, b.BundleRevision,
		b.PolicyRevision, b.ValiditySeconds, b.IssuedAt.UTC().UnixNano(),
		b.ValidUntil.UTC().UnixNano(), len(b.Occurrences))

	occs := make([]Occurrence, len(b.Occurrences))
	copy(occs, b.Occurrences)
	sort.Slice(occs, func(i, j int) bool {
		if occs[i].RuleID != occs[j].RuleID {
			return occs[i].RuleID < occs[j].RuleID
		}
		if occs[i].LogicalSlotKey != occs[j].LogicalSlotKey {
			return occs[i].LogicalSlotKey < occs[j].LogicalSlotKey
		}
		return occs[i].ID < occs[j].ID
	})
	for _, occ := range occs {
		_, _ = fmt.Fprintf(mac, "|occ:%s:%s:%s:%s:%s:%s:%s:%d:%d",
			occ.ID, occ.RuleID, occ.LogicalSlotKey, occ.Class,
			occ.Authority, occ.LockScreenTitle, occ.UnlockedBody,
			occ.NotBefore.UTC().UnixNano(), occ.ExpiresAt.UTC().UnixNano())
	}
	return hex.EncodeToString(mac.Sum(nil))
}
