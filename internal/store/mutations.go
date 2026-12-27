package store

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gosuda/dsquid-agent/internal/domain"
	"github.com/gosuda/dsquid-agent/internal/integrations/googlecalendar"
	"github.com/gosuda/dsquid-agent/internal/notify"
	"github.com/gosuda/dsquid-agent/internal/planning"
	"github.com/gosuda/dsquid-agent/internal/protocol"
)

func expectedRevision(env *protocol.CommandEnvelope) (int64, error) {
	if env.Precondition.Kind != "revision" || env.Precondition.Revision == nil {
		return 0, domain.NewFieldError(domain.ErrInvalidEnvelope, "precondition", env.Operation+" requires revision precondition")
	}
	return *env.Precondition.Revision, nil
}

func (s *Store) lookupReceiptLocked(scope string, epoch int64, idemKey, currentCmdID, digest string) (*protocol.CommandReply, error) {
	var (
		receiptID, origCmdID, storedDigest, targetKind, targetID, outcome, ownerTime, effectsJSON string
		committedRev                                                                              sql.NullInt64
		bodyErased                                                                                int
	)
	err := s.db.QueryRow(`
		SELECT receipt_id, original_command_id, keyed_digest, target_kind, target_id,
		       terminal_outcome, committed_revision, owner_time, effect_ids_json, body_erased
		FROM command_receipts
		WHERE principal_scope = ? AND owner_epoch = ? AND idempotency_key = ?
	`, scope, epoch, idemKey).Scan(
		&receiptID, &origCmdID, &storedDigest, &targetKind, &targetID,
		&outcome, &committedRev, &ownerTime, &effectsJSON, &bodyErased,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	if storedDigest != digest {
		return nil, domain.NewError(domain.ErrIdempotencyConflict, "idempotency_key reused with different canonical request content")
	}

	var effects []string
	_ = json.Unmarshal([]byte(effectsJSON), &effects)
	target := &protocol.Target{Kind: targetKind, ID: targetID}
	var revPtr *int64
	if committedRev.Valid {
		v := committedRev.Int64
		revPtr = &v
	}

	if bodyErased == 1 {
		return &protocol.CommandReply{
			SchemaVersion:     protocol.SchemaVersionV1,
			CommandID:         currentCmdID,
			Outcome:           protocol.OutcomeReceiptBodyErased,
			ReceiptID:         receiptID,
			OriginalCommandID: origCmdID,
			Target:            target,
			CommittedRevision: revPtr,
			OwnerTime:         ownerTime,
			TerminalOutcome:   outcome,
			Replay:            true,
		}, nil
	}

	return &protocol.CommandReply{
		SchemaVersion:     protocol.SchemaVersionV1,
		CommandID:         currentCmdID,
		Outcome:           protocol.ReplyOutcome(outcome),
		ReceiptID:         receiptID,
		OriginalCommandID: origCmdID,
		Target:            target,
		CommittedRevision: revPtr,
		OwnerTime:         ownerTime,
		EffectIDs:         effects,
		Replay:            true,
	}, nil
}

func isDeviceFocusOrSupportOp(op string) bool {
	switch op {
	case protocol.OpFocusStart, protocol.OpFocusPause, protocol.OpFocusResume,
		protocol.OpFocusExtend, protocol.OpFocusStop,
		protocol.OpSupportStart, protocol.OpSupportStop, protocol.OpQuietSet:
		return true
	default:
		return false
	}
}

func (s *Store) dispatchDeviceOwnedLocked(
	auth protocol.AuthContext,
	env *protocol.CommandEnvelope,
	typedPayload any,
	payloadMap map[string]any,
	digest, receiptID, nowStr string,
) protocol.CommandReply {
	if !auth.LocalOwner {
		// Remote command against a device-owned resource stays Pending until owner acknowledges (API-011, MND-013, UX-009).
		return protocol.CommandReply{
			SchemaVersion:    protocol.SchemaVersionV1,
			CommandID:        env.CommandID,
			Outcome:          protocol.OutcomePendingOwner,
			ForwardingTicket: "fwd-" + uuid.NewString(),
			TargetOwner:      "paired-device-owner",
			LastKnownStatus:  "pending_remote_ack",
		}
	}

	var committedRev int64
	fenceApplied := false

	switch env.Operation {
	case protocol.OpFocusStart:
		fp := typedPayload.(protocol.FocusStartPayload)
		sess, err := s.focusMgr.Start(env.Target.ID, fp.DurationSeconds, fp.CueOffsetsSeconds, 12*time.Hour, "")
		if err != nil {
			return rejectedReply(env.CommandID, err)
		}
		committedRev = sess.Revision
	case protocol.OpFocusPause:
		revReq, err := expectedRevision(env)
		if err != nil {
			return rejectedReply(env.CommandID, err)
		}
		sess, err := s.focusMgr.Pause(env.Target.ID, revReq)
		if err != nil {
			return rejectedReply(env.CommandID, err)
		}
		committedRev = sess.Revision
	case protocol.OpFocusResume:
		revReq, err := expectedRevision(env)
		if err != nil {
			return rejectedReply(env.CommandID, err)
		}
		sess, err := s.focusMgr.Resume(env.Target.ID, revReq)
		if err != nil {
			return rejectedReply(env.CommandID, err)
		}
		committedRev = sess.Revision
	case protocol.OpFocusExtend:
		revReq, err := expectedRevision(env)
		if err != nil {
			return rejectedReply(env.CommandID, err)
		}
		extra, _ := extractIntField(payloadMap, "extra_seconds", 900)
		sess, err := s.focusMgr.Extend(env.Target.ID, revReq, extra)
		if err != nil {
			return rejectedReply(env.CommandID, err)
		}
		committedRev = sess.Revision
	case protocol.OpFocusStop:
		revReq, err := expectedRevision(env)
		if err != nil {
			return rejectedReply(env.CommandID, err)
		}
		sess, fenced, err := s.focusMgr.LocalStop(env.Target.ID, revReq)
		fenceApplied = fenced
		if err != nil {
			rep := rejectedReply(env.CommandID, err)
			rep.FenceApplied = fenced
			return rep
		}
		committedRev = sess.Revision
	case protocol.OpSupportStart:
		packID, _ := payloadMap["pack_id"].(string)
		if _, err := s.supportCat.Start(env.Target.ID, packID); err != nil {
			return rejectedReply(env.CommandID, err)
		}
		committedRev = 0
	case protocol.OpSupportStop:
		s.supportCat.Stop()
		committedRev = 1
	case protocol.OpQuietSet:
		scopeStr, _ := payloadMap["scope"].(string)
		scope := notify.QuietScope(scopeStr)
		switch scope {
		case notify.QuietNone, notify.QuietFocus, notify.QuietOptional, notify.QuietAll:
		default:
			return rejectedReply(env.CommandID, domain.NewFieldError(domain.ErrInvalidInput, "payload.scope", "invalid quiet scope"))
		}
		minutes, _ := extractIntField(payloadMap, "duration_minutes", 0)
		remoteOnline := true
		if ro, ok := payloadMap["remote_online"].(bool); ok {
			remoteOnline = ro
		}
		var until *time.Time
		untilResumed := false
		if minutes > 0 && scope != notify.QuietNone {
			u := time.Now().UTC().Add(time.Duration(minutes) * time.Minute)
			until = &u
		} else if scope != notify.QuietNone {
			untilResumed = true
		}
		pol := s.notifyEng.SetQuiet(scope, until, untilResumed, remoteOnline)
		quietCT, encErr := s.vault.EncryptJSON("quiet_policy:device", pol)
		if encErr != nil {
			return rejectedReply(env.CommandID, encErr)
		}
		if _, dbErr := s.db.Exec(`
			INSERT INTO aggregates (kind, id, revision, tombstoned, ciphertext, updated_at)
			VALUES ('quiet_policy', 'device', 1, 0, ?, ?)
			ON CONFLICT(kind, id) DO UPDATE SET
				revision = aggregates.revision + 1,
				tombstoned = 0,
				ciphertext = excluded.ciphertext,
				updated_at = excluded.updated_at
		`, quietCT, nowStr); dbErr != nil {
			return rejectedReply(env.CommandID, domain.NewError(domain.ErrStorageUnavailable, dbErr.Error()))
		}
		committedRev = 1
	}

	// Record receipt for idempotency
	encBody, encErr := s.vault.EncryptJSON("receipt:"+receiptID, map[string]any{"op": env.Operation})
	if encErr != nil {
		return rejectedReply(env.CommandID, encErr)
	}
	if _, dbErr := s.db.Exec(`
		INSERT INTO command_receipts (
			principal_scope, owner_epoch, idempotency_key, receipt_id, original_command_id,
			keyed_digest, operation, target_kind, target_id, terminal_outcome,
			committed_revision, owner_time, effect_ids_json, body_erased, encrypted_body
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '[]', 0, ?)
	`, auth.PrincipalScope, auth.OwnerEpoch, env.IdempotencyKey, receiptID, env.CommandID,
		digest, env.Operation, env.Target.Kind, env.Target.ID, string(protocol.OutcomeCommitted),
		committedRev, nowStr, encBody); dbErr != nil {
		return rejectedReply(env.CommandID, domain.NewError(domain.ErrStorageUnavailable, dbErr.Error()))
	}

	targetCopy := env.Target
	return protocol.CommandReply{
		SchemaVersion:     protocol.SchemaVersionV1,
		CommandID:         env.CommandID,
		Outcome:           protocol.OutcomeCommitted,
		ReceiptID:         receiptID,
		OriginalCommandID: env.CommandID,
		Target:            &targetCopy,
		CommittedRevision: &committedRev,
		OwnerTime:         nowStr,
		FenceApplied:      fenceApplied,
	}
}

func (s *Store) applyDomainMutationTx(
	tx *sql.Tx,
	env *protocol.CommandEnvelope,
	payload map[string]any,
	receiptID string,
	now time.Time,
) (int64, []string, error) {
	effectIDs := make([]string, 0)

	switch env.Operation {
	case protocol.OpTaskCreate:
		if err := s.requireAbsentTx(tx, "task", env.Target.ID); err != nil {
			return 0, nil, err
		}
		tk := domain.Task{
			ID:                env.Target.ID,
			Revision:          0,
			Title:             payload["title"].(string),
			State:             domain.TaskInbox,
			CreationReceiptID: receiptID,
			NextAction:        strField(payload, "next_action"),
			Notes:             strField(payload, "notes"),
			ContextTag:        strField(payload, "context"),
			CreatedAt:         now,
			UpdatedAt:         now,
		}
		if minM, ok := extractIntField(payload, "min_minutes", 0); ok {
			tk.MinMinutes = minM
		}
		if maxM, ok := extractIntField(payload, "max_minutes", 0); ok {
			tk.MaxMinutes = maxM
		}
		if dd := strField(payload, "deadline_date"); dd != "" {
			tk.Deadline = &domain.DeadlineValue{Kind: "date", Date: dd}
		}
		if err := s.putAggregateTx(tx, "task", tk.ID, tk.Revision, false, tk, now); err != nil {
			return 0, nil, err
		}
		return tk.Revision, effectIDs, nil

	case protocol.OpTaskReady, protocol.OpTaskStart, protocol.OpTaskPause,
		protocol.OpTaskBlock, protocol.OpTaskComplete, protocol.OpTaskDrop, protocol.OpTaskRestore:
		expRev, err := expectedRevision(env)
		if err != nil {
			return 0, nil, err
		}
		var tk domain.Task
		if err := s.loadAggregateAtRevisionTx(tx, "task", env.Target.ID, expRev, &tk); err != nil {
			return 0, nil, err
		}
		if err := tk.ApplyTransition(domain.TaskTransitionOp(env.Operation), receiptID, now); err != nil {
			return 0, nil, err
		}
		if err := s.putAggregateTx(tx, "task", tk.ID, tk.Revision, false, tk, now); err != nil {
			return 0, nil, err
		}
		return tk.Revision, effectIDs, nil

	case protocol.OpTaskArchive:
		expRev, err := expectedRevision(env)
		if err != nil {
			return 0, nil, err
		}
		var tk domain.Task
		if err := s.loadAggregateAtRevisionTx(tx, "task", env.Target.ID, expRev, &tk); err != nil {
			return 0, nil, err
		}
		rev, err := domain.NextRevision(tk.Revision)
		if err != nil {
			return 0, nil, err
		}
		tk.Archived = payload["archived"].(bool)
		tk.Revision = rev
		tk.UpdatedAt = now
		if err := s.putAggregateTx(tx, "task", tk.ID, tk.Revision, false, tk, now); err != nil {
			return 0, nil, err
		}
		return tk.Revision, effectIDs, nil

	case protocol.OpTaskUpdate:
		expRev, err := expectedRevision(env)
		if err != nil {
			return 0, nil, err
		}
		var tk domain.Task
		if err := s.loadAggregateAtRevisionTx(tx, "task", env.Target.ID, expRev, &tk); err != nil {
			return 0, nil, err
		}
		if title, ok := payload["title"].(string); ok {
			tk.Title = title
		}
		if na, ok := payload["next_action"].(string); ok {
			tk.NextAction = na
		}
		if notes, ok := payload["notes"].(string); ok {
			tk.Notes = notes
		}
		if ctx, ok := payload["context"].(string); ok {
			tk.ContextTag = ctx
		}
		if dd, ok := payload["deadline_date"].(string); ok {
			if dd == "" {
				tk.Deadline = nil
			} else {
				tk.Deadline = &domain.DeadlineValue{Kind: "date", Date: dd}
			}
		}
		if rawDeps, has := payload["dependencies"].([]any); has {
			newDeps := make([]string, 0, len(rawDeps))
			for _, d := range rawDeps {
				if ds, ok := d.(string); ok {
					newDeps = append(newDeps, ds)
				}
			}
			graph, err := s.loadDependencyGraphTx(tx)
			if err != nil {
				return 0, nil, err
			}
			if err := domain.ValidateDependencyAcyclic(tk.ID, newDeps, graph); err != nil {
				return 0, nil, err
			}
			tk.Dependencies = newDeps
		}
		rev, err := domain.NextRevision(tk.Revision)
		if err != nil {
			return 0, nil, err
		}
		tk.Revision = rev
		tk.UpdatedAt = now
		if err := s.putAggregateTx(tx, "task", tk.ID, tk.Revision, false, tk, now); err != nil {
			return 0, nil, err
		}
		return tk.Revision, effectIDs, nil

	case protocol.OpEventCreate:
		if err := s.requireAbsentTx(tx, "event", env.Target.ID); err != nil {
			return 0, nil, err
		}
		title := strField(payload, "title")
		if err := domain.ValidateTitle(title); err != nil {
			return 0, nil, err
		}
		allDay, _ := payload["all_day"].(bool)
		startAt := strField(payload, "start_at")
		endAt := strField(payload, "end_at")
		if err := domain.ValidateEventInterval(allDay, startAt, endAt); err != nil {
			return 0, nil, err
		}
		src := defaultStr(strField(payload, "source"), "native")
		if src != "native" && src != "google_calendar" {
			return 0, nil, domain.NewFieldError(domain.ErrInvalidInput, "source", "source must be native or google_calendar")
		}
		availability := defaultStr(strField(payload, "availability"), "busy")
		if availability != "busy" && availability != "free" && availability != "tentative" {
			return 0, nil, domain.NewFieldError(domain.ErrInvalidInput, "availability", "availability must be busy, free, or tentative")
		}
		visibility := defaultStr(strField(payload, "visibility"), "default")
		if visibility != "default" && visibility != "private" && visibility != "public" {
			return 0, nil, domain.NewFieldError(domain.ErrInvalidInput, "visibility", "visibility must be default, private, or public")
		}
		organizerSelf := true
		if rawOrg, has := payload["organizer_self"].(bool); has {
			organizerSelf = rawOrg
		}
		srcState := domain.EventNativeConfirmed
		if src == "google_calendar" {
			if organizerSelf {
				srcState = domain.EventProviderPending
			} else {
				srcState = domain.EventProviderSynced
			}
		}
		ev := domain.CalendarEvent{
			ID:               env.Target.ID,
			Revision:         0,
			CalendarID:       defaultStr(strField(payload, "calendar_id"), "cal-primary"),
			Title:            title,
			AllDay:           allDay,
			StartAt:          startAt,
			EndAt:            endAt,
			Zone:             defaultStr(strField(payload, "zone"), "Asia/Seoul"),
			Location:         strField(payload, "location"),
			PublicNotes:      strField(payload, "public_notes"),
			PrivatePrepNotes: strField(payload, "private_prep_notes"),
			Availability:     availability,
			Visibility:       visibility,
			OrganizerSelf:    organizerSelf,
			AttendeeStatus:   strField(payload, "attendee_status"),
			Source:           src,
			SourceState:      srcState,
			UpdatedAt:        now,
		}
		if err := s.putAggregateTx(tx, "event", ev.ID, ev.Revision, false, ev, now); err != nil {
			return 0, nil, err
		}
		if src == "google_calendar" && organizerSelf {
			effID := "eff-" + uuid.NewString()
			effectIDs = append(effectIDs, effID)
			if err := s.insertOutboxTx(tx, effID, ev.ID, "google_calendar.create", ev, now); err != nil {
				return 0, nil, err
			}
		}
		return 0, effectIDs, nil

	case protocol.OpEventMove:
		expRev, err := expectedRevision(env)
		if err != nil {
			return 0, nil, err
		}
		var ev domain.CalendarEvent
		if err := s.loadAggregateAtRevisionTx(tx, "event", env.Target.ID, expRev, &ev); err != nil {
			return 0, nil, err
		}
		if !ev.OrganizerSelf && ev.Source != "native" {
			return 0, nil, domain.NewError(domain.ErrAuthorityDenied, "cannot move event organized by another person")
		}
		newStart := strField(payload, "start_at")
		newEnd := strField(payload, "end_at")
		if err := domain.ValidateEventInterval(ev.AllDay, newStart, newEnd); err != nil {
			return 0, nil, err
		}
		rev, err := domain.NextRevision(ev.Revision)
		if err != nil {
			return 0, nil, err
		}
		ev.Revision = rev
		ev.UpdatedAt = now
		if z := strField(payload, "zone"); z != "" {
			ev.Zone = z
		}
		if ev.Source == "google_calendar" {
			// CAL-009: Preserve last-confirmed start/end until provider confirms!
			ev.DesiredStartAt = newStart
			ev.DesiredEndAt = newEnd
			ev.SourceState = domain.EventProviderPending
			effID := "eff-" + uuid.NewString()
			effectIDs = append(effectIDs, effID)
			if err := s.insertOutboxTx(tx, effID, ev.ID, "google_calendar.patch", ev, now); err != nil {
				return 0, nil, err
			}
		} else {
			ev.StartAt = newStart
			ev.EndAt = newEnd
		}
		if err := s.putAggregateTx(tx, "event", ev.ID, ev.Revision, false, ev, now); err != nil {
			return 0, nil, err
		}
		return ev.Revision, effectIDs, nil

	case protocol.OpEventRSVP:
		expRev, err := expectedRevision(env)
		if err != nil {
			return 0, nil, err
		}
		var ev domain.CalendarEvent
		if err := s.loadAggregateAtRevisionTx(tx, "event", env.Target.ID, expRev, &ev); err != nil {
			return 0, nil, err
		}
		rsvp, vErr := googlecalendar.ValidateAttendeeRSVP(strField(payload, "status"), ev.OrganizerSelf, false)
		if vErr != nil {
			return 0, nil, vErr
		}
		rev, err := domain.NextRevision(ev.Revision)
		if err != nil {
			return 0, nil, err
		}
		ev.AttendeeStatus = rsvp.Status
		ev.Revision = rev
		ev.UpdatedAt = now
		if ev.Source == "google_calendar" {
			ev.SourceState = domain.EventProviderPending
			effID := "eff-" + uuid.NewString()
			effectIDs = append(effectIDs, effID)
			if err := s.insertOutboxTx(tx, effID, ev.ID, "google_calendar.rsvp", map[string]string{
				"event_id": ev.ID,
				"status":   rsvp.Status,
				"comment":  rsvp.Comment, // Always empty: zero personal justification disclosed (PRV-006)
			}, now); err != nil {
				return 0, nil, err
			}
		}
		if err := s.putAggregateTx(tx, "event", ev.ID, ev.Revision, false, ev, now); err != nil {
			return 0, nil, err
		}
		return ev.Revision, effectIDs, nil

	case protocol.OpBlockCreate:
		if err := s.requireAbsentTx(tx, "block", env.Target.ID); err != nil {
			return 0, nil, err
		}
		title := strField(payload, "title")
		if err := domain.ValidateTitle(title); err != nil {
			return 0, nil, err
		}
		startAt := strField(payload, "start_at")
		endAt := strField(payload, "end_at")
		if err := domain.ValidateEventInterval(false, startAt, endAt); err != nil {
			return 0, nil, err
		}
		role := domain.BlockRole(defaultStr(strField(payload, "role"), string(domain.BlockRoleWork)))
		switch role {
		case domain.BlockRoleWork, domain.BlockRolePreparation, domain.BlockRoleTravel, domain.BlockRoleTransition, domain.BlockRoleRecovery:
		default:
			return 0, nil, domain.NewFieldError(domain.ErrInvalidInput, "role", "role must be work, preparation, travel, transition, or recovery")
		}
		flexible := true
		if fl, ok := payload["flexible"].(bool); ok {
			flexible = fl
		}
		pinned, _ := payload["pinned"].(bool)
		protected, _ := payload["protected"].(bool)
		if role == domain.BlockRoleRecovery {
			protected = true
			flexible = false
		}
		blk := domain.TimeBlock{
			ID:            env.Target.ID,
			Revision:      0,
			Title:         title,
			Role:          role,
			StartAt:       startAt,
			EndAt:         endAt,
			Zone:          defaultStr(strField(payload, "zone"), "Asia/Seoul"),
			Flexible:      flexible,
			Pinned:        pinned,
			Protected:     protected,
			TaskID:        strField(payload, "task_id"),
			LinkedEventID: strField(payload, "linked_event_id"),
			PrivateNotes:  strField(payload, "private_notes"),
			UpdatedAt:     now,
		}
		if err := s.putAggregateTx(tx, "block", blk.ID, blk.Revision, false, blk, now); err != nil {
			return 0, nil, err
		}
		return 0, effectIDs, nil

	case protocol.OpBlockMove:
		expRev, err := expectedRevision(env)
		if err != nil {
			return 0, nil, err
		}
		var blk domain.TimeBlock
		if err := s.loadAggregateAtRevisionTx(tx, "block", env.Target.ID, expRev, &blk); err != nil {
			return 0, nil, err
		}
		newStart := strField(payload, "start_at")
		newEnd := strField(payload, "end_at")
		if err := domain.ValidateEventInterval(false, newStart, newEnd); err != nil {
			return 0, nil, err
		}
		rev, err := domain.NextRevision(blk.Revision)
		if err != nil {
			return 0, nil, err
		}
		blk.StartAt = newStart
		blk.EndAt = newEnd
		if z := strField(payload, "zone"); z != "" {
			blk.Zone = z
		}
		blk.Revision = rev
		blk.UpdatedAt = now
		if err := s.putAggregateTx(tx, "block", blk.ID, blk.Revision, false, blk, now); err != nil {
			return 0, nil, err
		}
		return blk.Revision, effectIDs, nil

	case protocol.OpBlockDelete:
		// DOM-006, PROD-005: Removing a time block tombstones ONLY the block, never its task!
		expRev, err := expectedRevision(env)
		if err != nil {
			return 0, nil, err
		}
		var blk domain.TimeBlock
		if err := s.loadAggregateAtRevisionTx(tx, "block", env.Target.ID, expRev, &blk); err != nil {
			return 0, nil, err
		}
		rev, err := domain.NextRevision(blk.Revision)
		if err != nil {
			return 0, nil, err
		}
		// DOM-014: Tombstone retains no private payload text
		if _, err := tx.Exec(`
			UPDATE aggregates SET revision = ?, tombstoned = 1, ciphertext = NULL, updated_at = ?
			WHERE kind = 'block' AND id = ?
		`, rev, now.Format(time.RFC3339), blk.ID); err != nil {
			return 0, nil, domain.NewError(domain.ErrStorageUnavailable, err.Error())
		}
		return rev, effectIDs, nil

	case protocol.OpGoalCreate:
		if err := s.requireAbsentTx(tx, "goal", env.Target.ID); err != nil {
			return 0, nil, err
		}
		title := strField(payload, "title")
		if err := domain.ValidateTitle(title); err != nil {
			return 0, nil, err
		}
		g := domain.Goal{
			ID:                 env.Target.ID,
			Revision:           0,
			Title:              title,
			Direction:          strField(payload, "direction"),
			DefinitionOfEnough: defaultStr(strField(payload, "definition_of_enough"), "Chosen outcome reached without burnout"),
			State:              domain.GoalActive,
			ReviewDate:         strField(payload, "review_date"),
			UpdatedAt:          now,
		}
		if err := s.putAggregateTx(tx, "goal", g.ID, g.Revision, false, g, now); err != nil {
			return 0, nil, err
		}
		return 0, effectIDs, nil

	case protocol.OpGoalTransition:
		expRev, err := expectedRevision(env)
		if err != nil {
			return 0, nil, err
		}
		var g domain.Goal
		if err := s.loadAggregateAtRevisionTx(tx, "goal", env.Target.ID, expRev, &g); err != nil {
			return 0, nil, err
		}
		nextState := domain.GoalState(strField(payload, "state"))
		switch nextState {
		case domain.GoalActive, domain.GoalPaused, domain.GoalRetired, domain.GoalMet:
		default:
			return 0, nil, domain.NewFieldError(domain.ErrInvalidInput, "state", "invalid goal state")
		}
		rev, err := domain.NextRevision(g.Revision)
		if err != nil {
			return 0, nil, err
		}
		g.State = nextState
		g.Revision = rev
		g.UpdatedAt = now
		if err := s.putAggregateTx(tx, "goal", g.ID, g.Revision, false, g, now); err != nil {
			return 0, nil, err
		}
		return g.Revision, effectIDs, nil

	case protocol.OpPlanDisrupt:
		tasks, _ := loadAllOfKindTx[domain.Task](s, tx, "task")
		events, _ := loadAllOfKindTx[domain.CalendarEvent](s, tx, "event")
		blocks, _ := loadAllOfKindTx[domain.TimeBlock](s, tx, "block")
		rejs, _ := loadAllOfKindTx[domain.RejectedPriority](s, tx, "rejected_priority")
		lateMin, _ := extractIntField(payload, "late_minutes", 20)
		prop, err := planning.ProposeDisruption(env.Target.ID, planning.ReplanRequest{
			HorizonDate:        defaultStr(strField(payload, "horizon_date"), now.Format("2006-01-02")),
			Zone:               defaultStr(strField(payload, "zone"), "Asia/Seoul"),
			Disruption:         planning.DisruptionKind(defaultStr(strField(payload, "disruption"), string(planning.DisruptionMakeTodaySmaller))),
			LateMinutes:        lateMin,
			FreezeUntil:        strField(payload, "freeze_until"),
			Tasks:              tasks,
			Events:             events,
			Blocks:             blocks,
			RejectedPriorities: rejs,
		})
		if err != nil {
			return 0, nil, err
		}
		if err := s.putAggregateTx(tx, "proposal", prop.ID, 0, false, prop, now); err != nil {
			return 0, nil, err
		}
		return 0, effectIDs, nil

	case protocol.OpPlanAccept:
		// DOM-009: Revalidate every affected block revision atomically before applying deltas!
		propID := strField(payload, "proposal_id")
		var prop planning.ReplanProposal
		if err := s.loadAggregateAnyRevisionTx(tx, "proposal", propID, &prop); err != nil {
			return 0, nil, err
		}
		for _, delta := range prop.Deltas {
			var blk domain.TimeBlock
			if err := s.loadAggregateAtRevisionTx(tx, "block", delta.BlockID, delta.BaseRevision, &blk); err != nil {
				return 0, nil, err
			}
			switch delta.Action {
			case "shift":
				rev, err := domain.NextRevision(blk.Revision)
				if err != nil {
					return 0, nil, err
				}
				blk.StartAt = delta.NewStartAt
				blk.EndAt = delta.NewEndAt
				blk.Revision = rev
				blk.UpdatedAt = now
				if err := s.putAggregateTx(tx, "block", blk.ID, blk.Revision, false, blk, now); err != nil {
					return 0, nil, err
				}
			case "defer_to_inbox":
				rev, err := domain.NextRevision(blk.Revision)
				if err != nil {
					return 0, nil, err
				}
				if _, err := tx.Exec(`
					UPDATE aggregates SET revision = ?, tombstoned = 1, ciphertext = NULL, updated_at = ?
					WHERE kind = 'block' AND id = ?
				`, rev, now.Format(time.RFC3339), blk.ID); err != nil {
					return 0, nil, domain.NewError(domain.ErrStorageUnavailable, err.Error())
				}
			}
		}
		return 1, effectIDs, nil

	case protocol.OpCheckpointSave:
		nextRev := int64(0)
		var existing domain.Checkpoint
		isUpdate := false
		if env.Precondition.Kind == "absent" {
			if err := s.requireAbsentTx(tx, "checkpoint", env.Target.ID); err != nil {
				return 0, nil, err
			}
		} else {
			expRev, err := expectedRevision(env)
			if err != nil {
				return 0, nil, err
			}
			if err := s.loadAggregateAtRevisionTx(tx, "checkpoint", env.Target.ID, expRev, &existing); err != nil {
				return 0, nil, err
			}
			nextRev, err = domain.NextRevision(existing.Revision)
			if err != nil {
				return 0, nil, err
			}
			isUpdate = true
		}
		acceptedText := existing.AcceptedText
		if raw, has := payload["accepted_text"]; has {
			acceptedText, _ = raw.(string)
		}
		proposedText := existing.ProposedText
		if raw, has := payload["proposed_text"]; has {
			proposedText, _ = raw.(string)
		}
		nextAct := existing.NextConcreteAct
		if raw, has := payload["next_concrete_action"]; has {
			nextAct, _ = raw.(string)
		}
		if strings.TrimSpace(acceptedText) == "" && strings.TrimSpace(nextAct) == "" {
			return 0, nil, domain.NewFieldError(domain.ErrInvalidInput, "next_concrete_action", "checkpoint requires accepted_text or next_concrete_action")
		}
		defaultKind := "task"
		if isUpdate && existing.TargetKind != "" {
			defaultKind = existing.TargetKind
		}
		targetKind := defaultStr(strField(payload, "target_kind"), defaultKind)
		if targetKind != "task" && targetKind != "artifact" {
			return 0, nil, domain.NewFieldError(domain.ErrInvalidInput, "target_kind", "target_kind must be task or artifact")
		}
		targetID := existing.TargetID
		if raw, has := payload["target_id"]; has {
			targetID, _ = raw.(string)
		}
		cp := domain.Checkpoint{
			ID:              env.Target.ID,
			Revision:        nextRev,
			TargetKind:      targetKind,
			TargetID:        targetID,
			AcceptedText:    acceptedText,
			ProposedText:    proposedText,
			NextConcreteAct: nextAct,
			UpdatedAt:       now,
		}
		if err := s.putAggregateTx(tx, "checkpoint", cp.ID, cp.Revision, false, cp, now); err != nil {
			return 0, nil, err
		}
		return cp.Revision, effectIDs, nil

	case protocol.OpArtifactSave:
		nextRev := int64(0)
		var existing domain.Artifact
		isUpdate := false
		if env.Precondition.Kind == "absent" {
			if err := s.requireAbsentTx(tx, "artifact", env.Target.ID); err != nil {
				return 0, nil, err
			}
		} else {
			expRev, err := expectedRevision(env)
			if err != nil {
				return 0, nil, err
			}
			if err := s.loadAggregateAtRevisionTx(tx, "artifact", env.Target.ID, expRev, &existing); err != nil {
				return 0, nil, err
			}
			nextRev, err = domain.NextRevision(existing.Revision)
			if err != nil {
				return 0, nil, err
			}
			isUpdate = true
		}
		defaultKind := "brief"
		if isUpdate && existing.Kind != "" {
			defaultKind = existing.Kind
		}
		kind := defaultStr(strField(payload, "kind"), defaultKind)
		if kind != "brief" && kind != "draft" && kind != "note" {
			return 0, nil, domain.NewFieldError(domain.ErrInvalidInput, "kind", "artifact kind must be brief, draft, or note")
		}
		defaultTitle := "Untitled note"
		if isUpdate && existing.Title != "" {
			defaultTitle = existing.Title
		}
		title := defaultStr(strField(payload, "title"), defaultTitle)
		if err := domain.ValidateTitle(title); err != nil {
			return 0, nil, err
		}
		defaultInv := string(domain.InvolvementDraft)
		if isUpdate && existing.Involvement != "" {
			defaultInv = string(existing.Involvement)
		}
		inv := domain.InvolvementMode(defaultStr(strField(payload, "involvement"), defaultInv))
		if !inv.IsValid() {
			return 0, nil, domain.NewFieldError(domain.ErrInvalidInput, "involvement", "invalid involvement mode")
		}
		body := existing.Body
		if rawBody, has := payload["body"]; has {
			body, _ = rawBody.(string)
		}
		originThread := strField(payload, "origin_thread_id")
		if originThread == "" {
			originThread = existing.OriginThreadID
		}
		art := domain.Artifact{
			ID:                  env.Target.ID,
			Revision:            nextRev,
			Kind:                kind,
			Title:               title,
			Body:                body,
			Citations:           existing.Citations,
			UnresolvedQuestions: existing.UnresolvedQuestions,
			Assumptions:         existing.Assumptions,
			Involvement:         inv,
			SourceChanged:       existing.SourceChanged,
			OriginThreadID:      originThread,
			UpdatedAt:           now,
		}
		if err := s.putAggregateTx(tx, "artifact", art.ID, art.Revision, false, art, now); err != nil {
			return 0, nil, err
		}
		return art.Revision, effectIDs, nil

	case protocol.OpMemorySave:
		if err := s.requireAbsentTx(tx, "memory", env.Target.ID); err != nil {
			return 0, nil, err
		}
		statement := strField(payload, "statement")
		if err := domain.ValidateTitle(statement); err != nil {
			return 0, nil, domain.NewFieldError(domain.ErrInvalidInput, "statement", err.Error())
		}
		mem := domain.MemoryFact{
			ID:        env.Target.ID,
			Revision:  0,
			Statement: statement,
			Source:    defaultStr(strField(payload, "source"), "explicit_user_entry"),
			Purpose:   defaultStr(strField(payload, "purpose"), "user_chosen_accommodation"),
			Accepted:  true,
			UpdatedAt: now,
		}
		if err := s.putAggregateTx(tx, "memory", mem.ID, mem.Revision, false, mem, now); err != nil {
			return 0, nil, err
		}
		return 0, effectIDs, nil

	case protocol.OpMemoryForget:
		expRev, err := expectedRevision(env)
		if err != nil {
			return 0, nil, err
		}
		var mem domain.MemoryFact
		if err := s.loadAggregateAtRevisionTx(tx, "memory", env.Target.ID, expRev, &mem); err != nil {
			return 0, nil, err
		}
		rev, err := domain.NextRevision(mem.Revision)
		if err != nil {
			return 0, nil, err
		}
		// PRV-003, DOM-014: Tombstone and purge remembered ciphertext immediately
		if _, err := tx.Exec(`
			UPDATE aggregates SET revision = ?, tombstoned = 1, ciphertext = NULL, updated_at = ?
			WHERE kind = 'memory' AND id = ?
		`, rev, now.Format(time.RFC3339), mem.ID); err != nil {
			return 0, nil, domain.NewError(domain.ErrStorageUnavailable, err.Error())
		}
		return rev, effectIDs, nil

	case protocol.OpPriorityReject:
		if err := s.requireAbsentTx(tx, "rejected_priority", env.Target.ID); err != nil {
			return 0, nil, err
		}
		itemID := strings.TrimSpace(strField(payload, "item_id"))
		if itemID == "" {
			return 0, nil, domain.NewFieldError(domain.ErrInvalidInput, "item_id", "priority.reject requires non-empty item_id")
		}
		rp := domain.RejectedPriority{
			ID:     env.Target.ID,
			Scope:  defaultStr(strField(payload, "scope"), "today"),
			ItemID: itemID,
			Reason: strField(payload, "reason"),
			At:     now,
		}
		if err := s.putAggregateTx(tx, "rejected_priority", env.Target.ID, 0, false, rp, now); err != nil {
			return 0, nil, err
		}
		return 0, effectIDs, nil

	default:
		return 0, nil, domain.NewError(domain.ErrUnsupportedOperation, "unhandled operation "+env.Operation)
	}
}
