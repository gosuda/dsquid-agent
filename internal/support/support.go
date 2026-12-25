// Package support implements reviewed, finite, versioned support packs with
// local modality exclusions, a silent low-input rest route, and unconditional
// Stop / Skip / Return controls without unprovable environmental claims
// ("You are safe now" is forbidden per MND-017) (MND-014..MND-017, UX-010).
package support

import (
	"strings"
	"sync"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

// Modality tags sensory or body channels so user exclusions filter and halt packs immediately (MND-016).
type Modality string

const (
	ModalitySilentRest  Modality = "silent_rest"
	ModalityAudio       Modality = "audio"
	ModalityClosedEyes  Modality = "closed_eyes"
	ModalityBreathFocus Modality = "breath_focus"
	ModalityBodyScan    Modality = "body_scanning"
	ModalityMovement    Modality = "movement"
	ModalityTouch       Modality = "touch"
	ModalityVisualText  Modality = "visual_text"
)

var forbiddenUnprovableClaims = []string{
	"you are safe now",
	"resets your nervous system",
	"reset your nervous system",
}

// Pack is an inert, reviewed, redistributable support item—never model-improvised therapy (MND-015).
type Pack struct {
	ID              string     `json:"id"`
	Version         string     `json:"version"`
	Title           string     `json:"title"`
	Summary         string     `json:"summary"`
	Reviewer        string     `json:"reviewer"`
	RightsRecord    string     `json:"rights_record"`
	Locale          string     `json:"locale"`
	Reviewed        bool       `json:"reviewed"`
	DurationSeconds int        `json:"duration_seconds,omitempty"`
	Modalities      []Modality `json:"modalities"`
	Steps           []string   `json:"steps"`
}

// Validate checks MND-015 and MND-017 provenance, rights, and copy safety invariants.
func (p Pack) Validate() error {
	if !p.Reviewed || strings.TrimSpace(p.Reviewer) == "" || strings.TrimSpace(p.RightsRecord) == "" {
		return domain.NewError(domain.ErrAuthorityDenied, "support pack requires explicit reviewer and documented redistribution rights (MND-015)")
	}
	if len(p.Steps) == 0 {
		return domain.NewFieldError(domain.ErrInvalidInput, "steps", "support pack requires at least one finite step")
	}
	for _, step := range p.Steps {
		lower := strings.ToLower(step)
		for _, banned := range forbiddenUnprovableClaims {
			if strings.Contains(lower, banned) {
				return domain.NewFieldError(domain.ErrInvalidInput, "steps", "support pack asserts unprovable environmental or clinical claim forbidden by MND-015/MND-017")
			}
		}
	}
	return nil
}

// ActivePlayback tracks an optional user-initiated support session with direct Stop/Skip/Return (MND-017).
type ActivePlayback struct {
	SessionID   string `json:"session_id"`
	PackID      string `json:"pack_id"`
	PackVersion string `json:"pack_version"`
	CurrentStep int    `json:"current_step"`
	TotalSteps  int    `json:"total_steps"`
	Active      bool   `json:"active"`
}

// Catalog manages reviewed support packs, user modality exclusions, and playback state.
type Catalog struct {
	mu         sync.Mutex
	packs      map[string]Pack
	order      []string
	exclusions map[Modality]bool
	playback   *ActivePlayback
}

// NewDefaultCatalog returns Agenda's first-party reviewed gentle support options,
// always leading with a zero-exercise silent rest route (MND-014, UX-010).
func NewDefaultCatalog() *Catalog {
	items := []Pack{
		{
			ID:           "pack.silent-rest.v1",
			Version:      "1.0.0",
			Title:        "Quiet Rest (No Exercise)",
			Summary:      "Low-input quiet screen with zero prompts, zero timers, and direct return whenever you choose.",
			Reviewer:     "Agenda Accessibility & Co-Design Review Group",
			RightsRecord: "First-party CC0 / Agenda public specification text",
			Locale:       "en",
			Reviewed:     true,
			Modalities:   []Modality{ModalitySilentRest},
			Steps: []string{
				"Nothing is required right now. Take as much quiet space as you want, or press Return at any time.",
			},
		},
		{
			ID:              "pack.visual-orienting.v1",
			Version:         "1.0.0",
			Title:           "Gentle Room Orienting (Eyes Open)",
			Summary:         "Optional external visual anchoring without breath counting, closed eyes, or body scanning.",
			Reviewer:        "Agenda Accessibility & Co-Design Review Group",
			RightsRecord:    "First-party original copy",
			Locale:          "en",
			Reviewed:        true,
			DurationSeconds: 90,
			Modalities:      []Modality{ModalityVisualText},
			Steps: []string{
				"If comfortable, let your eyes rest on one neutral object across the room, such as a desk edge or window frame.",
				"Notice two simple visual details—like a matte texture or warm shadow—without needing to change anything.",
				"You can skip ahead, stop, or return directly to your workspace whenever ready.",
			},
		},
		{
			ID:              "pack.hand-warmth.v1",
			Version:         "1.0.0",
			Title:           "Tactile Surface Contact",
			Summary:         "Optional gentle hand movement against a desk, mug, or fabric.",
			Reviewer:        "Agenda Accessibility & Co-Design Review Group",
			RightsRecord:    "First-party original copy",
			Locale:          "en",
			Reviewed:        true,
			DurationSeconds: 60,
			Modalities:      []Modality{ModalityVisualText, ModalityMovement, ModalityTouch},
			Steps: []string{
				"If you like, rest one palm lightly on a solid surface nearby—wood, paper, or fabric.",
				"Notice whether the surface feels cool, warm, smooth, or textured.",
				"Release whenever you choose; there is nothing to score or complete.",
			},
		},
	}

	c := &Catalog{
		packs:      make(map[string]Pack, len(items)),
		order:      make([]string, 0, len(items)),
		exclusions: make(map[Modality]bool),
	}
	for _, p := range items {
		c.packs[p.ID] = p
		c.order = append(c.order, p.ID)
	}
	return c
}

// RegisterPack validates and installs an inert reviewed content pack without granting
// executable authority (PLG-001, MND-015, MND-017).
func (c *Catalog) RegisterPack(p Pack) error {
	if err := p.Validate(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, dup := c.packs[p.ID]; dup {
		return domain.NewError(domain.ErrAlreadyExists, "duplicate support pack ID refused (PLG-002)")
	}
	c.packs[p.ID] = p
	c.order = append(c.order, p.ID)
	return nil
}

// AvailablePacks returns reviewed packs filtered by current local modality exclusions (MND-016).
func (c *Catalog) AvailablePacks() []Pack {
	c.mu.Lock()
	defer c.mu.Unlock()

	out := make([]Pack, 0, len(c.order))
	for _, id := range c.order {
		p := c.packs[id]
		if p.Validate() != nil {
			continue
		}
		if c.isExcludedLocked(p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// Exclusions returns the active modality exclusions.
func (c *Catalog) Exclusions() []Modality {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]Modality, 0, len(c.exclusions))
	for m, on := range c.exclusions {
		if on {
			out = append(out, m)
		}
	}
	return out
}

// SetExclusion updates a modality exclusion and immediately stops any active owned
// playback using that modality (MND-016, MND-A13).
func (c *Catalog) SetExclusion(mod Modality, excluded bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if mod == ModalitySilentRest {
		return // Silent rest route remains available as low-input fallback (MND-014)
	}
	if excluded {
		c.exclusions[mod] = true
		if c.playback != nil && c.playback.Active {
			if p, ok := c.packs[c.playback.PackID]; ok && c.isExcludedLocked(p) {
				c.playback.Active = false
			}
		}
	} else {
		delete(c.exclusions, mod)
	}
}

// Start begins a reviewed, non-excluded pack deliberately chosen by the user (MND-014, MND-015).
func (c *Catalog) Start(sessionID, packID string) (*ActivePlayback, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	p, ok := c.packs[packID]
	if !ok {
		return nil, domain.NewError(domain.ErrAuthorityDenied, "unreviewed or unknown support pack cannot be activated")
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if c.isExcludedLocked(p) {
		return nil, domain.NewError(domain.ErrStateConflict, "support pack uses a currently excluded sensory modality")
	}
	c.playback = &ActivePlayback{
		SessionID:   sessionID,
		PackID:      p.ID,
		PackVersion: p.Version,
		CurrentStep: 0,
		TotalSteps:  len(p.Steps),
		Active:      true,
	}
	cp := *c.playback
	return &cp, nil
}

// Skip advances one step or finishes cleanly without requiring feedback (MND-017).
func (c *Catalog) Skip() *ActivePlayback {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.playback == nil || !c.playback.Active {
		return nil
	}
	c.playback.CurrentStep++
	if c.playback.CurrentStep >= c.playback.TotalSteps {
		c.playback.Active = false
	}
	cp := *c.playback
	return &cp
}

// Stop unconditionally cancels owned playback without restarting focus timers (MND-014, MND-017).
func (c *Catalog) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.playback != nil {
		c.playback.Active = false
	}
}

// CurrentPlayback returns a snapshot of the active support session, if any.
func (c *Catalog) CurrentPlayback() *ActivePlayback {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.playback == nil {
		return nil
	}
	cp := *c.playback
	return &cp
}

func (c *Catalog) isExcludedLocked(p Pack) bool {
	for _, m := range p.Modalities {
		if c.exclusions[m] {
			return true
		}
	}
	return false
}
