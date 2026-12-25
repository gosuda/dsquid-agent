// Package plugins implements Agenda's extension classification, manifest v1
// package admission, intersection capability broker, version-pinned workflow
// runner, and wazero-backed WASI preview1 sandboxed guest execution host
// (PLG-001..PLG-011, ARC-005, ARC-008).
package plugins

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

// ExtensionKind distinguishes the 5 normative extension kinds (PLG-001).
type ExtensionKind string

const (
	KindContentPack        ExtensionKind = "content_pack"
	KindWorkflow           ExtensionKind = "workflow"
	KindExecutablePlugin   ExtensionKind = "executable_plugin"
	KindTrustedConnector   ExtensionKind = "trusted_connector"
	KindModelReadableSkill ExtensionKind = "model_readable_skill"
)

// SupportedExecutableABI and runtime constants (PLG-003, PLG-005).
const (
	RuntimeWASIPreview1 = "wasi-preview1"
	HostABIV1           = "agenda-plugin-abi-v1"
)

// AllowedBrokerCapabilities enumerates the exact initial executable capability surface (PLG-004).
// Generic SQL, HTTP, filesystem, shell, or sensitive support records are excluded.
var AllowedBrokerCapabilities = map[string]bool{
	"tasks.read_selection":    true,
	"calendar.read_free_busy": true,
	"plan.submit_proposal":    true,
}

// ResourceLimits enforces finite ceilings across artifact, memory, time, and I/O (PLG-007).
// Zero or negative values are rejected ("No absent limit means unlimited").
type ResourceLimits struct {
	MaxArtifactBytes int    `json:"max_artifact_bytes"`
	MaxMemoryPages   uint32 `json:"max_memory_pages"` // 64 KiB per WASM page
	MaxTimeoutMs     int    `json:"max_timeout_ms"`
	MaxInputBytes    int    `json:"max_input_bytes"`
	MaxOutputBytes   int    `json:"max_output_bytes"`
	MaxStderrBytes   int    `json:"max_stderr_bytes"`
}

// HostCeilings defines the non-negotiable outer host limits (PLG-007).
var HostCeilings = ResourceLimits{
	MaxArtifactBytes: 2 * 1024 * 1024, // 2 MiB
	MaxMemoryPages:   64,              // 4 MiB linear memory
	MaxTimeoutMs:     2000,            // 2s per stateless proposal invocation
	MaxInputBytes:    64 * 1024,
	MaxOutputBytes:   64 * 1024,
	MaxStderrBytes:   16 * 1024,
}

func (l ResourceLimits) ValidateAgainstHost() error {
	if l.MaxArtifactBytes <= 0 || l.MaxArtifactBytes > HostCeilings.MaxArtifactBytes {
		return domain.NewFieldError(domain.ErrResourceLimit, "max_artifact_bytes", "must be positive and within 2 MiB host ceiling")
	}
	if l.MaxMemoryPages == 0 || l.MaxMemoryPages > HostCeilings.MaxMemoryPages {
		return domain.NewFieldError(domain.ErrResourceLimit, "max_memory_pages", "must be 1..64 pages")
	}
	if l.MaxTimeoutMs <= 0 || l.MaxTimeoutMs > HostCeilings.MaxTimeoutMs {
		return domain.NewFieldError(domain.ErrResourceLimit, "max_timeout_ms", "must be 1..2000 ms")
	}
	if l.MaxInputBytes <= 0 || l.MaxInputBytes > HostCeilings.MaxInputBytes ||
		l.MaxOutputBytes <= 0 || l.MaxOutputBytes > HostCeilings.MaxOutputBytes ||
		l.MaxStderrBytes <= 0 || l.MaxStderrBytes > HostCeilings.MaxStderrBytes {
		return domain.NewFieldError(domain.ErrResourceLimit, "io_bytes", "input/output/stderr byte limits must be positive and within host ceilings")
	}
	return nil
}

// OperationDecl binds one operation name and schema digests inside ManifestV1 (PLG-003).
type OperationDecl struct {
	Name               string `json:"name"`
	InputSchemaDigest  string `json:"input_schema_digest"`
	OutputSchemaDigest string `json:"output_schema_digest"`
}

// ManifestV1 implements the normative v1 extension manifest contract (PLG-002, PLG-003).
type ManifestV1 struct {
	PackageID            string          `json:"package_id"`
	PackageVersion       string          `json:"package_version"`
	SourceOrigin         string          `json:"source_origin"`
	ArtifactDigest       string          `json:"artifact_digest"` // "sha256:<hex>"
	Kind                 ExtensionKind   `json:"kind"`
	Runtime              string          `json:"runtime,omitempty"`
	HostABI              string          `json:"host_abi,omitempty"`
	Operations           []OperationDecl `json:"operations,omitempty"`
	RequiredCapabilities []string        `json:"required_capabilities,omitempty"`
	Limits               ResourceLimits  `json:"limits"`
}

// ComputeArtifactDigest returns "sha256:<lowercase-hex>" for raw artifact bytes.
func ComputeArtifactDigest(artifact []byte) string {
	sum := sha256.Sum256(artifact)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ValidateManifestAndArtifact enforces PLG-001..PLG-003:
// - Inert content packs and model-readable skills cannot carry executable runtime/tools.
// - Executable plugins must match exact SHA-256 artifact digest, WASI preview1 runtime,
//   supported host ABI, allowlisted capabilities, and finite resource limits.
func ValidateManifestAndArtifact(m ManifestV1, artifact []byte) error {
	if strings.TrimSpace(m.PackageID) == "" || strings.TrimSpace(m.PackageVersion) == "" {
		return domain.NewFieldError(domain.ErrInvalidInput, "package_id", "package_id and package_version are required")
	}
	switch m.Kind {
	case KindContentPack, KindModelReadableSkill:
		if m.Runtime != "" || len(m.Operations) > 0 || len(m.RequiredCapabilities) > 0 {
			return domain.NewError(domain.ErrAuthorityDenied, "inert content pack or model-readable skill cannot register executable runtime, operations, or grants (PLG-001)")
		}
		if m.ArtifactDigest != ComputeArtifactDigest(artifact) {
			return domain.NewError(domain.ErrAuthorityDenied, "package artifact digest mismatch")
		}
		return nil

	case KindWorkflow:
		if m.Runtime != "" {
			return domain.NewError(domain.ErrAuthorityDenied, "declarative workflow cannot install native or WASM code")
		}
		return nil

	case KindExecutablePlugin:
		if m.Runtime != RuntimeWASIPreview1 || m.HostABI != HostABIV1 {
			return domain.NewError(domain.ErrUnsupportedVersion, "executable plugin v1 requires runtime=wasi-preview1 and host_abi=agenda-plugin-abi-v1")
		}
		if err := m.Limits.ValidateAgainstHost(); err != nil {
			return err
		}
		if len(artifact) == 0 || len(artifact) > m.Limits.MaxArtifactBytes {
			return domain.NewError(domain.ErrResourceLimit, "plugin artifact empty or exceeds declared max_artifact_bytes")
		}
		if m.ArtifactDigest != ComputeArtifactDigest(artifact) {
			return domain.NewError(domain.ErrAuthorityDenied, "plugin artifact SHA-256 digest mismatch (PLG-002, PLG-003)")
		}
		if len(m.Operations) == 0 {
			return domain.NewFieldError(domain.ErrInvalidInput, "operations", "executable plugin must declare at least one operation")
		}
		seenOps := make(map[string]bool, len(m.Operations))
		for _, op := range m.Operations {
			if op.Name == "" || seenOps[op.Name] || op.InputSchemaDigest == "" || op.OutputSchemaDigest == "" {
				return domain.NewFieldError(domain.ErrInvalidInput, "operations", "duplicate or incomplete operation schema declaration")
			}
			seenOps[op.Name] = true
		}
		for _, capName := range m.RequiredCapabilities {
			if !AllowedBrokerCapabilities[capName] {
				return domain.NewFieldError(domain.ErrAuthorityDenied, "required_capabilities", fmt.Sprintf("capability %q is outside v1 broker surface", capName))
			}
		}
		return nil

	default:
		return domain.NewFieldError(domain.ErrInvalidInput, "kind", "unknown extension kind")
	}
}

// EffectiveAuthority computes the strict intersection of installed manifest capabilities,
// current host grant, and per-invocation scope (PLG-004).
func EffectiveAuthority(declared, hostGranted, invocationScope []string) map[string]bool {
	gSet := make(map[string]bool, len(hostGranted))
	for _, g := range hostGranted {
		if AllowedBrokerCapabilities[g] {
			gSet[g] = true
		}
	}
	sSet := make(map[string]bool, len(invocationScope))
	for _, s := range invocationScope {
		sSet[s] = true
	}
	eff := make(map[string]bool)
	for _, d := range declared {
		if gSet[d] && sSet[d] {
			eff[d] = true
		}
	}
	return eff
}

// WorkflowDefinition pins version, approved grants, and finite step budget (PLG-011).
type WorkflowDefinition struct {
	WorkflowID string   `json:"workflow_id"`
	Version    string   `json:"version"`
	Approved   bool     `json:"approved"` // Model-suggested edits stay false (draft) until user activates!
	Grants     []string `json:"grants"`
	Steps      []string `json:"steps"`
	MaxSteps   int      `json:"max_steps"`
}

// WorkflowRun tracks stable per-step execution receipts so Resume never replays
// completed steps or adopts an unapproved edited draft (PLG-011, PLG-A08).
type WorkflowRun struct {
	RunID          string          `json:"run_id"`
	PinnedID       string          `json:"pinned_workflow_id"`
	PinnedVersion  string          `json:"pinned_version"`
	CompletedSteps map[string]bool `json:"completed_steps"`
	Canceled       bool            `json:"canceled"`
}

func StartOrResumeWorkflow(def WorkflowDefinition, existing *WorkflowRun, execStep func(stepID string) error) (*WorkflowRun, int, error) {
	if !def.Approved {
		return nil, 0, domain.NewError(domain.ErrAuthorityDenied, "unapproved or model-drafted workflow cannot execute until explicitly activated (PLG-011)")
	}
	if def.MaxSteps < 1 || len(def.Steps) > def.MaxSteps {
		return nil, 0, domain.NewError(domain.ErrResourceLimit, "workflow exceeds finite step budget")
	}
	run := existing
	if run == nil {
		run = &WorkflowRun{
			RunID:          "wfrun:" + def.WorkflowID + ":" + def.Version,
			PinnedID:       def.WorkflowID,
			PinnedVersion:  def.Version,
			CompletedSteps: make(map[string]bool),
		}
	} else {
		if run.PinnedID != def.WorkflowID || run.PinnedVersion != def.Version {
			return run, 0, domain.NewError(domain.ErrStateConflict, "resuming workflow refuses silent version substitution (PLG-011)")
		}
		if run.Canceled {
			return run, 0, domain.NewError(domain.ErrStateConflict, "workflow run was canceled")
		}
	}

	executedNow := 0
	for _, stepID := range def.Steps {
		if run.CompletedSteps[stepID] {
			continue // Never replay an already-completed step on Resume!
		}
		if err := execStep(stepID); err != nil {
			return run, executedNow, err
		}
		run.CompletedSteps[stepID] = true
		executedNow++
	}
	return run, executedNow, nil
}
