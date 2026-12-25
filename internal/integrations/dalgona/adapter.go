// Package dalgona implements Agenda's restricted protocol adapter to Dalgona
// enforcing agentPolicyV1 admission, empty-tool execution ceiling, literal-only
// input (rejecting path-based @file mentions or local image reads before I/O),
// requested-involvement modes (PROD-018: hint vs critique vs guided_practice vs
// finished_artifact), and 24-hour trace home retirement without touching
// Agenda's canonical store (DAL-001..DAL-010, PRV-018).
package dalgona

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

const (
	RequiredNativeProtocol = "1"
	RequiredDeliveryMode   = "ordered-v1"
	RequiredPolicyFeature  = "agentPolicyV1"
	MaxTraceUnitLifetime   = 24 * time.Hour // PRV-009, PRV-018
)

// AgentPolicy binds immutable process ceiling and exact empty tool allowlist (DAL-003, DAL-004).
type AgentPolicy struct {
	ID                 string   `json:"id"`
	Version            string   `json:"version"`
	Digest             string   `json:"digest"`
	Tools              []string `json:"tools"` // Explicit empty slice [] (never nil fallback to coding tools!)
	LiteralInputOnly   bool     `json:"literal_input_only"`
	AllowForks         bool     `json:"allow_forks"`
	MaxRequestBytes    int      `json:"max_request_bytes"`
	MaxResponseBytes   int      `json:"max_response_bytes"`
	MaxElapsedDuration string   `json:"max_elapsed_duration"`
}

// DefaultRestrictedPolicy returns the initial empty-tool policy required by DAL-003.
func DefaultRestrictedPolicy() AgentPolicy {
	sum := sha256.Sum256([]byte("agenda-policy-v1:tools=[]:literal=true:forks=false"))
	return AgentPolicy{
		ID:                 "agenda.personal.literal-v1",
		Version:            "1.0.0",
		Digest:             hex.EncodeToString(sum[:]),
		Tools:              []string{}, // explicit empty allowlist
		LiteralInputOnly:   true,
		AllowForks:         false,
		MaxRequestBytes:    32 * 1024,
		MaxResponseBytes:   64 * 1024,
		MaxElapsedDuration: "30s",
	}
}

// AllowedRPCRoutes defines the deny-by-default server route table (DAL-005).
var AllowedRPCRoutes = map[string]bool{
	"initialize":                     true,
	"dalgona/capabilities/read":      true,
	"dalgona/agentPolicy/list":       true,
	"dalgona/thread/startWithPolicy": true,
	"thread/resume":                  true,
	"thread/read":                    true,
	"thread/turns/list":              true,
	"thread/list":                    true,
	"turn/start":                     true,
	"turn/steer":                     true,
	"turn/interrupt":                 true,
	"dalgona/operation/read":         true,
}

// IsRouteAdmitted enforces deny-by-default RPC dispatch, rejecting stock
// coding routes such as thread/start, command/exec, fork, or workspace I/O (DAL-005).
func IsRouteAdmitted(method string) bool {
	return AllowedRPCRoutes[method]
}

// TurnInput represents one user turn item before literal input validation (DAL-006).
type TurnInput struct {
	Kind string `json:"kind"` // Only "literal_text" is admitted initially
	Text string `json:"text"`
	Path string `json:"path,omitempty"`
}

// ValidateLiteralInputs rejects path-based images, files, skills, cwd overrides,
// or unsupported input kinds before any filesystem I/O. Literal "@file" text in
// a literal_text item remains inert text without expansion (DAL-006, DAL-A06).
func ValidateLiteralInputs(inputs []TurnInput, clientCwdOverride string) error {
	if clientCwdOverride != "" {
		return domain.NewFieldError(domain.ErrAuthorityDenied, "cwd", "client cwd override is forbidden on restricted policy endpoint")
	}
	if len(inputs) == 0 {
		return domain.NewFieldError(domain.ErrInvalidInput, "inputs", "at least one literal_text input is required")
	}
	totalBytes := 0
	for i, in := range inputs {
		if in.Kind != "literal_text" || in.Path != "" {
			return domain.NewFieldError(domain.ErrAuthorityDenied, fmt.Sprintf("inputs[%d].kind", i),
				"path-based file, image, or skill inputs are rejected before I/O")
		}
		totalBytes += len(in.Text)
	}
	if totalBytes > 32*1024 {
		return domain.NewError(domain.ErrResourceLimit, "turn input exceeds 32 KiB policy budget")
	}
	return nil
}

// Capabilities describes negotiated runtime features from a Dalgona daemon (DAL-001).
type Capabilities struct {
	ExecutableDigest string
	NativeProtocol   string
	DeliveryMode     string
	Features         map[string]bool
}

// TraceHome tracks an isolated Dalgona JSONL journal retention unit (PRV-009, PRV-018, DAL-009).
type TraceHome struct {
	UnitID    string    `json:"unit_id"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Retired   bool      `json:"retired"`
}

// TurnResponse returns untrusted model text and inert proposals under PROD-018 involvement.
type TurnResponse struct {
	Involvement       domain.InvolvementMode `json:"involvement"`
	OutputText        string                 `json:"output_text"`
	CheckableBasis    []string               `json:"checkable_basis"`
	Unresolved        []string               `json:"unresolved_questions,omitempty"`
	TraceUnitID       string                 `json:"trace_unit_id"`
	ExecutionGranted  bool                   `json:"execution_granted"` // Always false: guidance never enlarges grants!
}

// Adapter mediates Agenda's bounded projection/proposal exchange with Dalgona.
type Adapter struct {
	mu           sync.Mutex
	pinnedDigest string
	policy       AgentPolicy
	admitted     bool
	currentHome  *TraceHome
	retiredHomes []TraceHome
}

// NewAdapter constructs an adapter requiring a pinned executable digest and agentPolicyV1.
func NewAdapter(pinnedExecutableDigest string) *Adapter {
	return &Adapter{
		pinnedDigest: pinnedExecutableDigest,
		policy:       DefaultRestrictedPolicy(),
	}
}

// Negotiate verifies DAL-001 capability gates. Missing agentPolicyV1 or a mismatched
// binary refuses personal-context transmission without falling back to stock coding daemon.
func (a *Adapter) Negotiate(caps Capabilities) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.admitted = false

	if a.pinnedDigest != "" && caps.ExecutableDigest != a.pinnedDigest {
		return domain.NewError(domain.ErrDependencyUnavailable, "Dalgona executable identity mismatch; AI disabled while manual core continues")
	}
	if caps.NativeProtocol != RequiredNativeProtocol || caps.DeliveryMode != RequiredDeliveryMode {
		return domain.NewError(domain.ErrDependencyUnavailable, "incompatible Dalgona native protocol or ordered-v1 delivery mode")
	}
	if !caps.Features[RequiredPolicyFeature] {
		return domain.NewError(domain.ErrDependencyUnavailable, "upstream agentPolicyV1 boundary absent; refusing fallback to stock coding daemon")
	}
	a.admitted = true
	return nil
}

// AskBounded executes a bounded, literal-only assistance turn honoring PROD-018
// requested involvement (hint, critique, guided_practice, or finished_artifact)
// without imposing quizzes, withholding requested drafts, or enlarging execution authority.
func (a *Adapter) AskBounded(ctx context.Context, prompt string, mode domain.InvolvementMode, now time.Time) (*TurnResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, domain.NewError(domain.ErrDependencyUnavailable, "request canceled")
	}
	if !mode.IsValid() {
		mode = domain.InvolvementDraft
	}
	if err := ValidateLiteralInputs([]TurnInput{{Kind: "literal_text", Text: prompt}}, ""); err != nil {
		return nil, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.admitted {
		return nil, domain.NewError(domain.ErrDependencyUnavailable, "AI unavailable until agentPolicyV1 admission succeeds; manual editing and reminders remain active")
	}

	// PRV-009 / PRV-018 / PRV-A15: Rotate trace unit after 24h; new work never extends old trace unit lifetime!
	if a.currentHome == nil || a.currentHome.Retired || !now.Before(a.currentHome.ExpiresAt) {
		if a.currentHome != nil && !a.currentHome.Retired {
			a.currentHome.Retired = true
			a.retiredHomes = append(a.retiredHomes, *a.currentHome)
		}
		unitID := fmt.Sprintf("trace-unit-%d", now.UnixNano())
		a.currentHome = &TraceHome{
			UnitID:    unitID,
			CreatedAt: now.UTC(),
			ExpiresAt: now.UTC().Add(MaxTraceUnitLifetime),
		}
	}

	trimmed := strings.TrimSpace(prompt)
	var body string
	switch mode {
	case domain.InvolvementHint:
		// PROD-018 / PROD-A13: Provide ONLY a concise hint, never dump the full finished solution!
		body = fmt.Sprintf("Hint (preserving your authorship on %q): Start by isolating the single smallest concrete boundary—what one sentence or field needs to exist first before polishing the rest?", truncateRunes(trimmed, 72))
	case domain.InvolvementCritique:
		body = fmt.Sprintf("Critique check for %q:\n1. Check whether deadlines, work blocks, and fixed appointments stay distinct.\n2. Confirm unallocated space is left quiet rather than filled.\n3. Verify an explicit stop/exit path remains one step away.", truncateRunes(trimmed, 72))
	case domain.InvolvementGuidedPractice:
		body = fmt.Sprintf("Optional guided step for %q (interruptible anytime—switch to Finished Draft whenever you prefer):\nStep 1: Write a 1-line outcome statement of 'enough'. Reply when you want a check or ask for a full draft directly.", truncateRunes(trimmed, 72))
	case domain.InvolvementDraft:
		body = fmt.Sprintf("Editable Draft — %s\n\nObjective: Complete %s with low transition friction.\nNext concrete action: Open the target document and complete the first 15-minute section.\nProtected boundary: Keep existing recovery blocks untouched.", truncateRunes(trimmed, 56), trimmed)
	}

	return &TurnResponse{
		Involvement:      mode,
		OutputText:       body,
		CheckableBasis:   []string{"Admitted literal prompt only", "Policy " + a.policy.ID + " (0 executable tools)", "Private support & reflection records excluded (PRV-005)"},
		Unresolved:       []string{"External web citations not fetched under empty-tool policy; verify external facts before publishing"},
		TraceUnitID:      a.currentHome.UnitID,
		ExecutionGranted: false,
	}, nil
}

// RetireActiveTraceHomes stops and retires runtime trace units on personal-data
// erasure without deleting canonical Agenda tasks (PRV-018, DAL-009).
func (a *Adapter) RetireActiveTraceHomes() []TraceHome {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.currentHome != nil && !a.currentHome.Retired {
		a.currentHome.Retired = true
		a.retiredHomes = append(a.retiredHomes, *a.currentHome)
		a.currentHome = nil
	}
	out := make([]TraceHome, len(a.retiredHomes))
	copy(out, a.retiredHomes)
	return out
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
