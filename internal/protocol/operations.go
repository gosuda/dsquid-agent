package protocol

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

// Closed operation names admitted by the v1 Agenda command boundary (API-001, API-012).
const (
	OpTaskCreate     = "task.create"
	OpTaskUpdate     = "task.update"
	OpTaskReady      = "task.ready"
	OpTaskStart      = "task.start"
	OpTaskPause      = "task.pause"
	OpTaskBlock      = "task.block"
	OpTaskComplete   = "task.complete"
	OpTaskDrop       = "task.drop"
	OpTaskRestore    = "task.restore"
	OpTaskArchive    = "task.archive"
	OpFocusStart     = "focus.start"
	OpFocusPause     = "focus.pause"
	OpFocusResume    = "focus.resume"
	OpFocusExtend    = "focus.extend"
	OpFocusStop      = "focus.stop"
	OpSupportStart   = "support.start"
	OpSupportStop    = "support.stop"
	OpQuietSet       = "quiet.set"
	OpEventCreate    = "event.create"
	OpEventMove      = "event.move"
	OpEventRSVP      = "event.rsvp"
	OpBlockCreate    = "block.create"
	OpBlockMove      = "block.move"
	OpBlockDelete    = "block.delete"
	OpGoalCreate     = "goal.create"
	OpGoalTransition = "goal.transition"
	OpPlanDisrupt    = "plan.disrupt"
	OpPlanAccept     = "plan.accept"
	OpCheckpointSave = "checkpoint.save"
	OpArtifactSave   = "artifact.save"
	OpMemorySave     = "memory.save"
	OpMemoryForget   = "memory.forget"
	OpPriorityReject = "priority.reject"
)

// FocusStartPayload validates the closed focus.start payload and semantic ordering
// required by API-015 and MND-006 (FIX-003, FIX-004, FIX-013..FIX-017).
type FocusStartPayload struct {
	DurationSeconds   int   `json:"duration_seconds"`
	CueOffsetsSeconds []int `json:"cue_offsets_seconds"`
}

func requireTargetAndPrecondition(env *CommandEnvelope, expectedTargetKind, expectedPrecondKind string) error {
	if env.Target.Kind != expectedTargetKind {
		return domain.NewFieldError(domain.ErrInvalidEnvelope, "target.kind", fmt.Sprintf("%s requires target.kind = %s", env.Operation, expectedTargetKind))
	}
	if expectedPrecondKind != "" && env.Precondition.Kind != expectedPrecondKind {
		return domain.NewFieldError(domain.ErrInvalidEnvelope, "precondition.kind", fmt.Sprintf("%s requires %s precondition", env.Operation, expectedPrecondKind))
	}
	if env.Precondition.Kind == "revision" && env.Precondition.Revision == nil {
		return domain.NewFieldError(domain.ErrInvalidEnvelope, "precondition.revision", "revision precondition requires integer revision")
	}
	return nil
}

func requireAllowedFields(payloadMap map[string]any, op string, allowed map[string]bool) error {
	for k := range payloadMap {
		if !allowed[k] {
			return domain.NewFieldError(domain.ErrInvalidEnvelope, "payload."+k, fmt.Sprintf("unknown field in %s payload", op))
		}
	}
	return nil
}

// ValidateOperationPayload enforces closed per-operation target kinds, precondition
// kinds, and closed payload schemas before domain execution (API-012, API-015).
func ValidateOperationPayload(env *CommandEnvelope, payloadMap map[string]any) (any, error) {
	switch env.Operation {
	case OpTaskCreate:
		if err := requireTargetAndPrecondition(env, "task", "absent"); err != nil {
			return nil, err
		}
		allowed := map[string]bool{"title": true, "next_action": true, "notes": true, "context": true, "min_minutes": true, "max_minutes": true, "deadline_date": true}
		if err := requireAllowedFields(payloadMap, env.Operation, allowed); err != nil {
			return nil, err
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
		if err := requireTargetAndPrecondition(env, "task", "revision"); err != nil {
			return nil, err
		}
		if len(payloadMap) != 0 {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload", "transition payload must be an empty object")
		}
		return payloadMap, nil

	case OpTaskArchive:
		if err := requireTargetAndPrecondition(env, "task", "revision"); err != nil {
			return nil, err
		}
		if len(payloadMap) != 1 {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload", "task.archive requires exactly {archived: boolean}")
		}
		if _, ok := payloadMap["archived"].(bool); !ok {
			return nil, domain.NewFieldError(domain.ErrInvalidInput, "payload.archived", "archived must be boolean")
		}
		return payloadMap, nil

	case OpTaskUpdate:
		if err := requireTargetAndPrecondition(env, "task", "revision"); err != nil {
			return nil, err
		}
		if len(payloadMap) == 0 {
			return nil, domain.NewFieldError(domain.ErrInvalidInput, "payload", "task.update requires at least one field")
		}
		allowed := map[string]bool{"title": true, "next_action": true, "notes": true, "context": true, "deadline_date": true, "dependencies": true}
		if err := requireAllowedFields(payloadMap, env.Operation, allowed); err != nil {
			return nil, err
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
		if err := requireTargetAndPrecondition(env, "focus_session", "absent"); err != nil {
			return nil, err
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
		if err := requireTargetAndPrecondition(env, "focus_session", "revision"); err != nil {
			return nil, err
		}
		if len(payloadMap) != 0 {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload", "payload must be empty object")
		}
		return payloadMap, nil

	case OpFocusExtend:
		if err := requireTargetAndPrecondition(env, "focus_session", "revision"); err != nil {
			return nil, err
		}
		if len(payloadMap) != 1 {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload", "focus.extend requires exact {extra_seconds}")
		}
		extra, err := extractExactInt(payloadMap, "extra_seconds")
		if err != nil || extra < 60 || extra > 43200 {
			return nil, domain.NewFieldError(domain.ErrInvalidInput, "payload.extra_seconds", "extra_seconds must be 60..43200")
		}
		return payloadMap, nil

	case OpSupportStart:
		if err := requireTargetAndPrecondition(env, "support_session", ""); err != nil {
			return nil, err
		}
		if err := requireAllowedFields(payloadMap, env.Operation, map[string]bool{"pack_id": true}); err != nil {
			return nil, err
		}
		return payloadMap, nil

	case OpSupportStop:
		if err := requireTargetAndPrecondition(env, "support_session", ""); err != nil {
			return nil, err
		}
		if len(payloadMap) != 0 {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload", "support.stop payload must be empty")
		}
		return payloadMap, nil

	case OpQuietSet:
		if err := requireTargetAndPrecondition(env, "quiet_policy", ""); err != nil {
			return nil, err
		}
		if err := requireAllowedFields(payloadMap, env.Operation, map[string]bool{"scope": true, "duration_minutes": true, "remote_online": true}); err != nil {
			return nil, err
		}
		return payloadMap, nil

	case OpEventCreate:
		if err := requireTargetAndPrecondition(env, "event", "absent"); err != nil {
			return nil, err
		}
		allowed := map[string]bool{
			"calendar_id": true, "title": true, "all_day": true, "start_at": true, "end_at": true,
			"zone": true, "location": true, "public_notes": true, "private_prep_notes": true,
			"availability": true, "visibility": true, "source": true,
			"organizer_self": true, "attendee_status": true,
		}
		if err := requireAllowedFields(payloadMap, env.Operation, allowed); err != nil {
			return nil, err
		}
		if rawOrg, has := payloadMap["organizer_self"]; has {
			if _, ok := rawOrg.(bool); !ok {
				return nil, domain.NewFieldError(domain.ErrInvalidInput, "payload.organizer_self", "organizer_self must be boolean")
			}
		}
		if rawAtt, has := payloadMap["attendee_status"]; has {
			att, ok := rawAtt.(string)
			if !ok || (att != "accepted" && att != "tentative" && att != "declined") {
				return nil, domain.NewFieldError(domain.ErrInvalidInput, "payload.attendee_status", "attendee_status must be accepted, tentative, or declined")
			}
		}
		return payloadMap, nil

	case OpEventMove:
		if err := requireTargetAndPrecondition(env, "event", "revision"); err != nil {
			return nil, err
		}
		if err := requireAllowedFields(payloadMap, env.Operation, map[string]bool{"start_at": true, "end_at": true, "zone": true}); err != nil {
			return nil, err
		}
		return payloadMap, nil

	case OpEventRSVP:
		if err := requireTargetAndPrecondition(env, "event", "revision"); err != nil {
			return nil, err
		}
		// PRV-006 / CAL-007: Attendee RSVP accepts strictly {status} — never requiring or soliciting personal/health reasons!
		if len(payloadMap) != 1 {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload", "event.rsvp requires exact {status}")
		}
		if err := requireAllowedFields(payloadMap, env.Operation, map[string]bool{"status": true}); err != nil {
			return nil, err
		}
		status, ok := payloadMap["status"].(string)
		if !ok || (status != "accepted" && status != "tentative" && status != "declined") {
			return nil, domain.NewFieldError(domain.ErrInvalidInput, "payload.status", "status must be accepted, tentative, or declined")
		}
		return payloadMap, nil

	case OpBlockCreate:
		if err := requireTargetAndPrecondition(env, "block", "absent"); err != nil {
			return nil, err
		}
		allowed := map[string]bool{
			"title": true, "role": true, "start_at": true, "end_at": true, "zone": true,
			"flexible": true, "pinned": true, "protected": true, "task_id": true,
			"linked_event_id": true, "private_notes": true,
		}
		if err := requireAllowedFields(payloadMap, env.Operation, allowed); err != nil {
			return nil, err
		}
		return payloadMap, nil

	case OpBlockMove:
		if err := requireTargetAndPrecondition(env, "block", "revision"); err != nil {
			return nil, err
		}
		if err := requireAllowedFields(payloadMap, env.Operation, map[string]bool{"start_at": true, "end_at": true, "zone": true}); err != nil {
			return nil, err
		}
		return payloadMap, nil

	case OpBlockDelete:
		if err := requireTargetAndPrecondition(env, "block", "revision"); err != nil {
			return nil, err
		}
		if len(payloadMap) != 0 {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload", "block.delete payload must be empty")
		}
		return payloadMap, nil

	case OpGoalCreate:
		if err := requireTargetAndPrecondition(env, "goal", "absent"); err != nil {
			return nil, err
		}
		allowed := map[string]bool{"title": true, "direction": true, "definition_of_enough": true, "review_date": true}
		if err := requireAllowedFields(payloadMap, env.Operation, allowed); err != nil {
			return nil, err
		}
		return payloadMap, nil

	case OpGoalTransition:
		if err := requireTargetAndPrecondition(env, "goal", "revision"); err != nil {
			return nil, err
		}
		if err := requireAllowedFields(payloadMap, env.Operation, map[string]bool{"state": true}); err != nil {
			return nil, err
		}
		return payloadMap, nil

	case OpPlanDisrupt:
		if err := requireTargetAndPrecondition(env, "proposal", "absent"); err != nil {
			return nil, err
		}
		allowed := map[string]bool{"disruption": true, "horizon_date": true, "zone": true, "late_minutes": true, "freeze_until": true}
		if err := requireAllowedFields(payloadMap, env.Operation, allowed); err != nil {
			return nil, err
		}
		return payloadMap, nil

	case OpPlanAccept:
		if err := requireTargetAndPrecondition(env, "plan", ""); err != nil {
			return nil, err
		}
		if err := requireAllowedFields(payloadMap, env.Operation, map[string]bool{"proposal_id": true}); err != nil {
			return nil, err
		}
		return payloadMap, nil

	case OpCheckpointSave:
		if err := requireTargetAndPrecondition(env, "checkpoint", ""); err != nil {
			return nil, err
		}
		allowed := map[string]bool{"target_kind": true, "target_id": true, "accepted_text": true, "proposed_text": true, "next_concrete_action": true}
		if err := requireAllowedFields(payloadMap, env.Operation, allowed); err != nil {
			return nil, err
		}
		return payloadMap, nil

	case OpArtifactSave:
		if err := requireTargetAndPrecondition(env, "artifact", ""); err != nil {
			return nil, err
		}
		allowed := map[string]bool{"kind": true, "title": true, "body": true, "involvement": true, "origin_thread_id": true}
		if err := requireAllowedFields(payloadMap, env.Operation, allowed); err != nil {
			return nil, err
		}
		return payloadMap, nil

	case OpMemorySave:
		if err := requireTargetAndPrecondition(env, "memory", "absent"); err != nil {
			return nil, err
		}
		allowed := map[string]bool{"statement": true, "source": true, "purpose": true}
		if err := requireAllowedFields(payloadMap, env.Operation, allowed); err != nil {
			return nil, err
		}
		return payloadMap, nil

	case OpMemoryForget:
		if err := requireTargetAndPrecondition(env, "memory", "revision"); err != nil {
			return nil, err
		}
		if len(payloadMap) != 0 {
			return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload", "memory.forget payload must be empty")
		}
		return payloadMap, nil

	case OpPriorityReject:
		if err := requireTargetAndPrecondition(env, "rejected_priority", "absent"); err != nil {
			return nil, err
		}
		allowed := map[string]bool{"scope": true, "item_id": true, "reason": true}
		if err := requireAllowedFields(payloadMap, env.Operation, allowed); err != nil {
			return nil, err
		}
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
