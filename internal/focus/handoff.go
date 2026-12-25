package focus

import (
	"github.com/gosuda/dsquid-agent/internal/domain"
	"github.com/gosuda/dsquid-agent/internal/support"
)

// PauseAndGround implements MND-014 / MND-A06: pauses the active Focus session
// FIRST, then attempts to start the user-selected reviewed support pack.
// If playback cannot start (e.g., excluded sensory modality or unreviewed pack),
// Focus remains paused and the error is returned without claiming both succeeded.
func (m *Manager) PauseAndGround(
	focusSessionID string,
	expectedRevision int64,
	catalog *support.Catalog,
	supportSessionID, packID string,
) (*Session, *support.ActivePlayback, error) {
	pausedSess, err := m.Pause(focusSessionID, expectedRevision)
	if err != nil {
		return nil, nil, err
	}
	if catalog == nil {
		return pausedSess, nil, domain.NewError(domain.ErrDependencyUnavailable, "focus paused; support catalog unavailable")
	}
	pb, playErr := catalog.Start(supportSessionID, packID)
	if playErr != nil {
		return pausedSess, nil, playErr
	}
	return pausedSess, pb, nil
}

// RecordRemoteHistory synchronizes a stopped or expired Focus receipt uploaded
// from another paired device without starting any timer, taking ownership, or
// admitting cues on this device (MND-003, NOT-014, NOT-A10).
func (m *Manager) RecordRemoteHistory(remote Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if remote.OwnerDeviceID == m.deviceID {
		return domain.NewError(domain.ErrStateConflict, "remote history sync applies only to distinct paired device owners")
	}
	if !remote.State.IsTerminal() {
		return domain.NewError(domain.ErrStateConflict, "live focus transfer is outside v1 contract; only terminal receipts synchronize history")
	}
	cp := cloneSession(&remote)
	for i := range cp.Cues {
		if cp.Cues[i].Status == CuePending {
			cp.Cues[i].Status = CueExpired
		}
	}
	m.sessions[cp.ID] = cp
	return nil
}
