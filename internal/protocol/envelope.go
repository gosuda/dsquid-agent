// Package protocol implements closed version-1 command envelopes, strict wire
// limits (64 KiB, depth 32, duplicate-key and invalid-UTF-8 rejection),
// RFC 8785 JSON Canonicalization Scheme (JCS), HMAC-SHA-256 keyed digests,
// and closed reply unions (API-001..API-016).
package protocol

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/gosuda/dsquid-agent/internal/domain"
)

const (
	SchemaVersionV1 = "1"
	MaxEnvelopeSize = 64 * 1024 // 64 KiB (API-014)
	MaxNestingDepth = 32        // Depth 32 (API-014)
)

// Target identifies one aggregate kind and canonical lowercase UUID (API-002).
type Target struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// Precondition specifies either expected-absent or expected-revision (API-002).
type Precondition struct {
	Kind     string `json:"kind"`               // "absent" | "revision"
	Revision *int64 `json:"revision,omitempty"` // 0..9007199254740991
}

// CommandEnvelope is the closed version-1 mutation envelope (API-002).
// Caller-supplied actor, grant, policy, or epoch fields are rejected.
type CommandEnvelope struct {
	SchemaVersion  string          `json:"schema_version"`
	CommandID      string          `json:"command_id"`
	IdempotencyKey string          `json:"idempotency_key"`
	Operation      string          `json:"operation"`
	Target         Target          `json:"target"`
	Precondition   Precondition    `json:"precondition"`
	Payload        json.RawMessage `json:"payload"`
}

// ReplyOutcome enumerates the five closed reply outcomes (API-009).
type ReplyOutcome string

const (
	OutcomeCommitted         ReplyOutcome = "committed"
	OutcomeRejected          ReplyOutcome = "rejected"
	OutcomePendingOwner      ReplyOutcome = "pending_owner"
	OutcomeUncertain         ReplyOutcome = "uncertain"
	OutcomeReceiptBodyErased ReplyOutcome = "receipt_body_erased"
)

// CommandReply is the closed tagged reply envelope (API-009).
type CommandReply struct {
	SchemaVersion     string              `json:"schema_version"`
	CommandID         string              `json:"command_id"`
	Outcome           ReplyOutcome        `json:"outcome"`
	ReceiptID         string              `json:"receipt_id,omitempty"`
	OriginalCommandID string              `json:"original_command_id,omitempty"`
	Target            *Target             `json:"target,omitempty"`
	CommittedRevision *int64              `json:"committed_revision,omitempty"`
	OwnerTime         string              `json:"owner_time,omitempty"`
	EffectIDs         []string            `json:"effect_ids,omitempty"`
	Replay            bool                `json:"replay,omitempty"`
	FenceApplied      bool                `json:"fence_applied,omitempty"`
	ForwardingTicket  string              `json:"forwarding_ticket,omitempty"`
	TargetOwner       string              `json:"target_owner,omitempty"`
	LastKnownStatus   string              `json:"last_known_status,omitempty"`
	TerminalOutcome   string              `json:"terminal_local_outcome,omitempty"`
	Error             *domain.DomainError `json:"error,omitempty"`
}

// AuthContext carries trusted transport identity outside the caller's envelope (API-004).
type AuthContext struct {
	PrincipalScope string
	DeviceID       string
	OwnerEpoch     int64
	LocalOwner     bool
	AllowedOps     map[string]bool // nil = full first-party owner access
}

// DecodeAndValidateEnvelope checks byte size, UTF-8 validity, nesting depth,
// duplicate JSON keys, closed envelope fields, UUID formats, and precondition rules.
func DecodeAndValidateEnvelope(raw []byte) (*CommandEnvelope, any, error) {
	if len(raw) == 0 {
		return nil, nil, domain.NewError(domain.ErrInvalidEnvelope, "empty command envelope")
	}
	if len(raw) > MaxEnvelopeSize {
		return nil, nil, domain.NewError(domain.ErrResourceLimit, "command envelope exceeds 64 KiB limit")
	}
	if !utf8.Valid(raw) {
		return nil, nil, domain.NewError(domain.ErrInvalidEnvelope, "command envelope contains invalid UTF-8")
	}

	parsedTree, err := parseStrictJSON(raw)
	if err != nil {
		return nil, nil, err
	}
	rootObj, ok := parsedTree.(map[string]any)
	if !ok {
		return nil, nil, domain.NewError(domain.ErrInvalidEnvelope, "command envelope root must be a JSON object")
	}

	allowedTop := map[string]bool{
		"schema_version":  true,
		"command_id":      true,
		"idempotency_key": true,
		"operation":       true,
		"target":          true,
		"precondition":    true,
		"payload":         true,
	}
	for k := range rootObj {
		if !allowedTop[k] {
			return nil, nil, domain.NewFieldError(domain.ErrInvalidEnvelope, k, "unknown or caller-asserted authority field is forbidden")
		}
	}
	for req := range allowedTop {
		if _, exists := rootObj[req]; !exists {
			return nil, nil, domain.NewFieldError(domain.ErrInvalidEnvelope, req, "missing required envelope field")
		}
	}

	var env CommandEnvelope
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	if err := dec.Decode(&env); err != nil {
		return nil, nil, domain.NewError(domain.ErrInvalidEnvelope, "malformed envelope structure")
	}

	if env.SchemaVersion != SchemaVersionV1 {
		return nil, nil, domain.NewError(domain.ErrUnsupportedVersion, "unsupported schema_version")
	}

	cmdUUID, err := parseStrictUUID(env.CommandID)
	if err != nil {
		return nil, nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "command_id", "must be a valid UUID")
	}
	idemUUID, err := parseStrictUUID(env.IdempotencyKey)
	if err != nil {
		return nil, nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "idempotency_key", "must be a valid UUID")
	}
	targetUUID, err := parseStrictUUID(env.Target.ID)
	if err != nil {
		return nil, nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "target.id", "must be a valid UUID")
	}
	env.CommandID = cmdUUID
	env.IdempotencyKey = idemUUID
	env.Target.ID = targetUUID

	// Validate closed target object
	targetMap, ok := rootObj["target"].(map[string]any)
	if !ok || len(targetMap) != 2 {
		return nil, nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "target", "target must contain only kind and id")
	}

	// Validate closed precondition object
	preMap, ok := rootObj["precondition"].(map[string]any)
	if !ok {
		return nil, nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "precondition", "precondition must be an object")
	}
	switch env.Precondition.Kind {
	case "absent":
		if len(preMap) != 1 || env.Precondition.Revision != nil {
			return nil, nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "precondition", "absent precondition cannot include revision")
		}
	case "revision":
		if len(preMap) != 2 || env.Precondition.Revision == nil {
			return nil, nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "precondition", "revision precondition requires exact integer revision")
		}
		revNum, ok := preMap["revision"].(json.Number)
		if !ok || strings.ContainsAny(revNum.String(), ".eE") {
			return nil, nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "precondition.revision", "revision must be an exact integer")
		}
		revVal := *env.Precondition.Revision
		if revVal < 0 || revVal > domain.MaxSafeRevision {
			return nil, nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "precondition.revision", "revision out of safe range 0..9007199254740991")
		}
	default:
		return nil, nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "precondition.kind", "precondition kind must be absent or revision")
	}

	payloadMap, ok := rootObj["payload"].(map[string]any)
	if !ok {
		return nil, nil, domain.NewFieldError(domain.ErrInvalidEnvelope, "payload", "payload must be a closed JSON object")
	}

	return &env, payloadMap, nil
}

// ComputeKeyedDigest computes HMAC-SHA-256(epochKey, JCS(canonical_request))
// excluding command_id and idempotency_key and normalizing native UUIDs to
// lowercase while preserving user strings and array order verbatim (API-003, PRV-010).
func ComputeKeyedDigest(epochKey []byte, env *CommandEnvelope, payloadMap any) (string, error) {
	if len(epochKey) < 16 {
		return "", domain.NewError(domain.ErrStorageUnavailable, "missing or short owner-store epoch key")
	}
	preObj := map[string]any{"kind": env.Precondition.Kind}
	if env.Precondition.Kind == "revision" && env.Precondition.Revision != nil {
		preObj["revision"] = json.Number(strconv.FormatInt(*env.Precondition.Revision, 10))
	}
	canonicalObj := map[string]any{
		"schema_version": env.SchemaVersion,
		"operation":      env.Operation,
		"target": map[string]any{
			"kind": env.Target.Kind,
			"id":   strings.ToLower(env.Target.ID),
		},
		"precondition": preObj,
		"payload":      payloadMap,
	}
	canonicalBytes, err := CanonicalizeJCS(canonicalObj)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, epochKey)
	_, _ = mac.Write(canonicalBytes)
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// CanonicalizeJCS serializes a parsed strict JSON value according to RFC 8785.
// Object properties are sorted lexicographically by UTF-16 code units.
func CanonicalizeJCS(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := writeJCS(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeJCS(buf *bytes.Buffer, v any) error {
	switch val := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if val {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case json.Number:
		// Validate integer/float representation
		s := val.String()
		if i, err := strconv.ParseInt(s, 10, 64); err == nil && !strings.ContainsAny(s, ".eE") {
			if i < -domain.MaxSafeRevision || i > domain.MaxSafeRevision {
				return domain.NewError(domain.ErrInvalidInput, "integer outside IEEE-754 safe range")
			}
			buf.WriteString(strconv.FormatInt(i, 10))
			return nil
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return domain.NewError(domain.ErrInvalidInput, "invalid numeric literal")
		}
		if f == 0 {
			buf.WriteString("0")
			return nil
		}
		buf.WriteString(strconv.FormatFloat(f, 'g', -1, 64))
	case int64:
		buf.WriteString(strconv.FormatInt(val, 10))
	case int:
		buf.WriteString(strconv.Itoa(val))
	case string:
		writeJCSString(buf, val)
	case []any:
		buf.WriteByte('[')
		for i, elem := range val {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeJCS(buf, elem); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			return compareUTF16(keys[i], keys[j]) < 0
		})
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeJCSString(buf, k)
			buf.WriteByte(':')
			if err := writeJCS(buf, val[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		return domain.NewError(domain.ErrInvalidEnvelope, fmt.Sprintf("unsupported JCS value %T", v))
	}
	return nil
}

func writeJCSString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			if r < 0x20 {
				buf.WriteString(fmt.Sprintf(`\u%04x`, r))
			} else {
				buf.WriteRune(r)
			}
		}
	}
	buf.WriteByte('"')
}

func compareUTF16(a, b string) int {
	ua := utf16.Encode([]rune(a))
	ub := utf16.Encode([]rune(b))
	n := len(ua)
	if len(ub) < n {
		n = len(ub)
	}
	for i := 0; i < n; i++ {
		if ua[i] != ub[i] {
			if ua[i] < ub[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(ua) < len(ub):
		return -1
	case len(ua) > len(ub):
		return 1
	default:
		return 0
	}
}

func parseStrictUUID(s string) (string, error) {
	if len(s) != 36 {
		return "", fmt.Errorf("uuid must be 36 chars")
	}
	u, err := uuid.Parse(s)
	if err != nil {
		return "", err
	}
	return strings.ToLower(u.String()), nil
}

// parseStrictJSON parses raw JSON while enforcing MaxNestingDepth, rejecting
// duplicate object keys at every level, and rejecting trailing garbage or lone surrogates.
func parseStrictJSON(raw []byte) (any, error) {
	// Reject UTF-16 lone surrogate escapes (\uD800..\uDFFF without valid pair)
	if hasUnpairedSurrogateEscape(raw) {
		return nil, domain.NewError(domain.ErrInvalidEnvelope, "JSON contains unpaired UTF-16 surrogate escape")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	val, err := readStrictValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, domain.NewError(domain.ErrInvalidEnvelope, "unexpected trailing tokens in JSON envelope")
	}
	return val, nil
}

func readStrictValue(dec *json.Decoder, depth int) (any, error) {
	if depth > MaxNestingDepth {
		return nil, domain.NewError(domain.ErrResourceLimit, "JSON nesting exceeds maximum depth 32")
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, domain.NewError(domain.ErrInvalidEnvelope, "invalid JSON syntax")
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			obj := make(map[string]any)
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, domain.NewError(domain.ErrInvalidEnvelope, "expected object key")
				}
				key, ok := kt.(string)
				if !ok {
					return nil, domain.NewError(domain.ErrInvalidEnvelope, "object key must be string")
				}
				if _, dup := obj[key]; dup {
					return nil, domain.NewFieldError(domain.ErrInvalidEnvelope, key, "duplicate JSON key is forbidden")
				}
				val, err := readStrictValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				obj[key] = val
			}
			end, err := dec.Token()
			if err != nil || end != json.Delim('}') {
				return nil, domain.NewError(domain.ErrInvalidEnvelope, "unclosed JSON object")
			}
			return obj, nil
		case '[':
			arr := make([]any, 0)
			for dec.More() {
				elem, err := readStrictValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				arr = append(arr, elem)
			}
			end, err := dec.Token()
			if err != nil || end != json.Delim(']') {
				return nil, domain.NewError(domain.ErrInvalidEnvelope, "unclosed JSON array")
			}
			return arr, nil
		default:
			return nil, domain.NewError(domain.ErrInvalidEnvelope, "unexpected JSON delimiter")
		}
	default:
		return t, nil
	}
}

func hasUnpairedSurrogateEscape(raw []byte) bool {
	for i := 0; i+5 < len(raw); i++ {
		if raw[i] != '\\' || raw[i+1] != 'u' {
			continue
		}
		// Count preceding backslashes so \\uD800 is not misclassified
		bs := 0
		for j := i; j >= 0 && raw[j] == '\\'; j-- {
			bs++
		}
		if bs%2 == 0 {
			continue
		}
		code, ok := parseHex4(raw[i+2 : i+6])
		if !ok {
			continue
		}
		if code >= 0xDC00 && code <= 0xDFFF {
			return true // low surrogate without preceding high surrogate
		}
		if code >= 0xD800 && code <= 0xDBFF {
			if i+11 >= len(raw) || raw[i+6] != '\\' || raw[i+7] != 'u' {
				return true
			}
			low, ok := parseHex4(raw[i+8 : i+12])
			if !ok || low < 0xDC00 || low > 0xDFFF {
				return true
			}
			i += 11
		}
	}
	return false
}

func parseHex4(b []byte) (uint16, bool) {
	if len(b) != 4 {
		return 0, false
	}
	var out uint16
	for _, c := range b {
		out <<= 4
		switch {
		case c >= '0' && c <= '9':
			out |= uint16(c - '0')
		case c >= 'a' && c <= 'f':
			out |= uint16(c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			out |= uint16(c - 'A' + 10)
		default:
			return 0, false
		}
	}
	return out, true
}
