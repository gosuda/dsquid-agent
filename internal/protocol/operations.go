package protocol

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

// Closed operation names admitted by the v1 Agenda command boundary (API-001, API-012).
const (
	OpTaskCreate       = "task.create"
	OpTaskUpdate       = "task.update"
	OpTaskReady        = "task.ready"
	OpTaskStart        = "task.start"
	OpTaskPause        = "task.pause"
	OpTaskBlock        = "task.block"
	OpTaskComplete     = "task.complete"
	OpTaskDrop         = "task.drop"
	OpTaskRestore      = "task.restore"
	OpTaskArchive      = "task.archive"
	OpFocusStart       = "focus.start"
	OpFocusPause       = "focus.pause"
	OpFocusResume      = "focus.resume"
	OpFocusExtend      = "focus.extend"
	OpFocusStop        = "focus.stop"
	OpSupportStart     = "support.start"
	OpSupportStop      = "support.stop"
	OpQuietSet         = "quiet.set"
	OpEventCreate      = "event.create"
	OpEventMove        = "event.move"
	OpBlockCreate      = "block.create"
	OpBlockMove        = "block.move"
	OpBlockDelete      = "block.delete"
	OpGoalCreate       = "goal.create"
	OpGoalTransition   = "goal.transition"
	OpPlanDisrupt      = "plan.disrupt"
	OpPlanAccept       = "plan.accept"
	OpCheckpointSave   = "checkpoint.save"
	OpArtifactSave     = "artifact.save"
	OpMemorySave       = "memory.save"
	OpMemoryForget     = "memory.forget"
	OpPriorityReject   = "priority.reject"
)

// FocusStartPayload validates the closed focus.start payload and semantic ordering
// required by API-015 and MND-006 (FIX-003, FIX-004, FIX-013..FIX-017).
type FocusStartPayload struct {
	DurationSeconds   int   `json:"duration_seconds"`
	CueOffsetsSeconds []int `json:"cue_offsets_seconds"`
}

// ValidateOperationPayload enforces closed per-operation target kinds, precondition
// kinds, and closed payload schemas before domain execution (API-012, API-015).
func ValidateOperationPayload(env *CommandEnvelope, payloadMap map[string]any) (any, error) {
	switch env.Operation {
	case OpTaskCreate:
		if env.Target.Kind != "task" {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "target.kind", "task.create requires target.kind = task")
		}
		if env.Precondition.Kind != "absent" {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "precondition.kind", "task.create requires absent precondition")
		}
		allowed := map[string]bool{"title": true, "next_action": true, "notes": true, "context": true, "min_minutes": true, "max_minutes": true, "deadline_date": true}
		for k := range payloadMap {
			if !allowed[k] {
				return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload."+k, "unknown field in task.create payload")
			}
		}
		rawTitle, ok := payloadMap["title"].(string)
		if !ok {
			return nil, domain.NewFieldError(domain.ErrInvalidInput, "payload.title", "title must be a string")
		}
		if err := domain.ValidateTitle(rawTitle); err != nil {
			return nil, err
		}
		return payloadMap, nil

	case OpTaskReady, OpTaskStart, OpTaskPause, OpTaskBlock, OpTaskComplete, OpTaskDrop, OpTaskRestore:
		if env.Target.Kind != "task" {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "target.kind", fmt.Sprintf("%s requires target.kind = task", env.Operation))
		}
		if env.Precondition.Kind != "revision" {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "precondition.kind", fmt.Sprintf("%s requires revision precondition", env.Operation))
		}
		if len(payloadMap) != 0 {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload", "transition payload must be an empty object")
		}
		return payloadMap, nil

	case OpTaskArchive:
		if env.Target.Kind != "task" || env.Precondition.Kind != "revision" {
			return nil, domain.NewError(domain.ErrInvalidEnvelope, "task.archive requires task target and revision precondition")
		}
		if len(payloadMap) != 1 {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload", "task.archive requires exactly {archived: boolean}")
		}
		if _, ok := payloadMap["archived"].(bool); !ok {
			return nil, domain.NewFieldError(domain.ErrInvalidInput, "payload.archived", "archived must be boolean")
		}
		return payloadMap, nil

	case OpTaskUpdate:
		if env.Target.Kind != "task" || env.Precondition.Kind != "revision" {
			return nil, domain.NewError(domain.ErrInvalidEnvelope, "task.update requires task target and revision precondition")
		}
		if len(payloadMap) == 0 {
			return nil, domain.NewFieldError(domain.ErrInvalidInput, "payload", "task.update requires at least one field")
		}
		allowed := map[string]bool{"title": true, "next_action": true, "notes": true, "context": true, "deadline_date": true, "dependencies": true}
		for k := range payloadMap {
			if !allowed[k] {
				return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload."+k, "unknown field in task.update")
			}
		}
		if rawTitle, has := payloadMap["title"]; has {
			s, ok := rawTitle.(string)
			if !ok {
				return nil, domain.NewFieldError(domain.ErrInvalidInput, "payload.title", "title must be string")
			}
			if err := domain.ValidateTitle(s); err != nil {
				return nil, err
			}
		}
		return payloadMap, nil

	case OpFocusStart:
		if env.Target.Kind != "focus_session" {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "target.kind", "focus.start requires target.kind = focus_session")
		}
		if env.Precondition.Kind != "absent" {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "precondition.kind", "focus.start requires absent precondition")
		}
		if len(payloadMap) != 2 {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload", "focus.start requires exact duration_seconds and cue_offsets_seconds")
		}
		dur, err := extractExactInt(payloadMap, "duration_seconds")
		if err != nil {
			return nil, err
		}
		if dur < 1 || dur > 86400 {
			return nil, domain.NewFieldError(domain.ErrInvalidInput, "payload.duration_seconds", "duration_seconds must be in 1..86400")
		}
		rawCues, ok := payloadMap["cue_offsets_seconds"].([]any)
		if !ok {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload.cue_offsets_seconds", "cue_offsets_seconds must be an array")
		}
		if len(rawCues) > 16 {
			return nil, domain.NewFieldError(domain.ErrInvalidInput, "payload.cue_offsets_seconds", "at most 16 cue offsets permitted")
		}
		cues := make([]int, 0, len(rawCues))
		seen := make(map[int]bool, len(rawCues))
		prev := 0
		for _, item := range rawCues {
			n, ok := item.(json.Number)
			if !ok {
				return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload.cue_offsets_seconds", "cue offset must be integer")
			}
			val, err := strconv.Atoi(n.String())
			if err != nil || val < 1 || val > 86400 {
				return nil, domain.NewFieldError(domain.ErrInvalidInput, "payload.cue_offsets_seconds", "cue offset must be integer 1..86400")
			}
			if seen[val] {
				return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload.cue_offsets_seconds", "duplicate cue offset")
			}
			seen[val] = true
			// Domain invariant (API-015, FIX-016, FIX-017): strictly increasing and <= duration
			if val <= prev {
				return nil, domain.NewFieldError(domain.ErrInvalidInput, "payload.cue_offsets_seconds", "cue offsets must be strictly increasing")
			}
			if val > dur {
				return nil, domain.NewFieldError(domain.ErrInvalidInput, "payload.cue_offsets_seconds", "cue offset cannot exceed chosen duration_seconds")
			}
			prev = val
			cues = append(cues, val)
		}
		return FocusStartPayload{DurationSeconds: dur, CueOffsetsSeconds: cues}, nil

	case OpFocusPause, OpFocusResume, OpFocusStop:
		if env.Target.Kind != "focus_session" {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "target.kind", "focus operation requires focus_session target")
		}
		if env.Precondition.Kind != "revision" {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "precondition.kind", "focus mutation requires revision precondition")
		}
		if len(payloadMap) != 0 {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload", "payload must be empty object")
		}
		return payloadMap, nil

	case OpFocusExtend:
		if env.Target.Kind != "focus_session" || env.Precondition.Kind != "revision" {
			return nil, domain.NewError(domain.ErrInvalidEnvelope, "focus.extend requires focus_session and revision")
		}
		extra, err := extractExactInt(payloadMap, "extra_seconds")
		if err != nil || extra < 60 || extra > 43200 {
			return nil, domain.NewFieldError(domain.ErrInvalidInput, "payload.extra_seconds", "extra_seconds must be 60..43200")
		}
		return payloadMap, nil

	case OpSupportStart, OpSupportStop, OpQuietSet, OpEventCreate, OpEventMove,
		OpBlockCreate, OpBlockMove, OpBlockDelete, OpGoalCreate, OpGoalTransition,
		OpPlanDisrupt, OpPlanAccept, OpCheckpointSave, OpArtifactSave,
		OpMemorySave, OpMemoryForget, OpPriorityReject:
		return payloadMap, nil

	default:
		return nil, domain.NewError(domain.ErrUnsupportedOperation, fmt.Sprintf("operation %q is not admitted by v1 contract", env.Operation))
	}
}

func extractExactInt(m map[string]any, key string) (int, error) {
	raw, ok := m[key]
	if !ok {
		return 0, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload."+key, "missing required integer field")
	}
	num, ok := raw.(json.Number)
	if !ok {
		return 0, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload."+key, "must be an integer")
	}
	val, err := strconv.Atoi(num.String())
	if err != nil {
		return 0, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload."+key, "must be an exact integer")
	}
	return val, nil
}
