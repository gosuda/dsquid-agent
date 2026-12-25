package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

type localKeyringFile struct {
	Version       int    `json:"version"`
	ContentKeyHex string `json:"content_key_hex"`
	EpochKeyHex   string `json:"epoch_key_hex"`
}

func isInMemoryDSN(dsn string) bool {
	trimmed := strings.TrimSpace(dsn)
	if trimmed == "" || trimmed == ":memory:" {
		return true
	}
	lower := strings.ToLower(trimmed)
	return strings.Contains(lower, "mode=memory") || strings.HasPrefix(lower, "file::memory:")
}

// CleanDSNBasePath extracts the filesystem SQLite path from a DSN or file: URI,
// returning ("", true) when the DSN denotes an in-memory SQLite database.
func CleanDSNBasePath(dsn string) (string, bool) {
	if isInMemoryDSN(dsn) {
		return "", true
	}
	cleaned := strings.TrimSpace(dsn)
	if idx := strings.IndexByte(cleaned, '?'); idx >= 0 {
		cleaned = cleaned[:idx]
	}
	if strings.HasPrefix(strings.ToLower(cleaned), "file://") {
		cleaned = cleaned[len("file://"):]
		if strings.HasPrefix(strings.ToLower(cleaned), "localhost/") {
			cleaned = cleaned[len("localhost"):]
		}
		if runtime.GOOS == "windows" && len(cleaned) >= 3 && cleaned[0] == '/' && cleaned[2] == ':' {
			cleaned = cleaned[1:]
		}
	} else if strings.HasPrefix(strings.ToLower(cleaned), "file:") {
		cleaned = cleaned[len("file:"):]
	}
	return cleaned, false
}

func keyringPathForDSN(dsn string) string {
	base, _ := CleanDSNBasePath(dsn)
	return base + ".keys"
}

func decode32ByteHexKey(name, rawHex string) ([]byte, error) {
	b, err := hex.DecodeString(strings.TrimSpace(rawHex))
	if err != nil || len(b) != 32 {
		return nil, domain.NewError(domain.ErrStorageUnavailable, fmt.Sprintf("%s must be 64 hex characters (32 bytes)", name))
	}
	return b, nil
}

func generate32RandomBytes() ([]byte, error) {
	buf := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return nil, domain.NewError(domain.ErrStorageUnavailable, "entropy unavailable for keyring generation")
	}
	return buf, nil
}

// ResolveOrCreateLocalKeyring resolves Agenda's 32-byte AES-256-GCM content key
// and 32-byte HMAC-SHA-256 epoch replay key across restarts so cmd/agenda,
// cmd/agenda-tui, and cmd/agenda-gui can share a persistent encrypted SQLite store
// without plaintext fallback (PRV-007, PRV-008).
//
// Precedence:
//  1. Explicit AGENDA_CONTENT_KEY + AGENDA_EPOCH_KEY hex environment pair (partial overrides fail closed so env secrets are never written to disk).
//  2. Ephemeral random keys when dsn is ":memory:" (or SQLite mode=memory).
//  3. Owner-only (0600) local keyring file "<dsn>.keys" alongside the SQLite file.
func ResolveOrCreateLocalKeyring(dsn, envContentHex, envEpochHex string) ([]byte, []byte, error) {
	hasContentEnv := strings.TrimSpace(envContentHex) != ""
	hasEpochEnv := strings.TrimSpace(envEpochHex) != ""
	if hasContentEnv != hasEpochEnv {
		return nil, nil, domain.NewError(
			domain.ErrStorageUnavailable,
			"AGENDA_CONTENT_KEY and AGENDA_EPOCH_KEY must both be provided together when overriding local keyring",
		)
	}
	if hasContentEnv && hasEpochEnv {
		contentKey, err := decode32ByteHexKey("AGENDA_CONTENT_KEY", envContentHex)
		if err != nil {
			return nil, nil, err
		}
		epochKey, err := decode32ByteHexKey("AGENDA_EPOCH_KEY", envEpochHex)
		if err != nil {
			return nil, nil, err
		}
		return contentKey, epochKey, nil
	}

	if isInMemoryDSN(dsn) {
		contentKey, err := generate32RandomBytes()
		if err != nil {
			return nil, nil, err
		}
		epochKey, err := generate32RandomBytes()
		if err != nil {
			return nil, nil, err
		}
		return contentKey, epochKey, nil
	}

	keyPath := keyringPathForDSN(dsn)
	info, statErr := os.Stat(keyPath)
	if statErr == nil {
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
			return nil, nil, domain.NewError(
				domain.ErrStorageUnavailable,
				fmt.Sprintf("refusing insecure keyring permissions %04o on %s (require 0600 owner-only)", info.Mode().Perm(), filepath.Base(keyPath)),
			)
		}
		raw, readErr := os.ReadFile(keyPath)
		if readErr != nil {
			return nil, nil, domain.NewError(domain.ErrStorageUnavailable, "failed to read local keyring")
		}
		var parsed localKeyringFile
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, nil, domain.NewError(domain.ErrStorageUnavailable, "corrupted local keyring JSON")
		}
		contentKey, err := decode32ByteHexKey("content_key_hex", parsed.ContentKeyHex)
		if err != nil {
			return nil, nil, err
		}
		epochKey, err := decode32ByteHexKey("epoch_key_hex", parsed.EpochKeyHex)
		if err != nil {
			return nil, nil, err
		}
		return contentKey, epochKey, nil
	}
	if !os.IsNotExist(statErr) {
		return nil, nil, domain.NewError(domain.ErrStorageUnavailable, statErr.Error())
	}

	contentKey, err := generate32RandomBytes()
	if err != nil {
		return nil, nil, err
	}
	epochKey, err := generate32RandomBytes()
	if err != nil {
		return nil, nil, err
	}

	payload, err := json.MarshalIndent(localKeyringFile{
		Version:       1,
		ContentKeyHex: hex.EncodeToString(contentKey),
		EpochKeyHex:   hex.EncodeToString(epochKey),
	}, "", "  ")
	if err != nil {
		return nil, nil, domain.NewError(domain.ErrStorageUnavailable, "failed to encode local keyring")
	}

	if err := WriteOwnerOnlyFileAtomic(keyPath, append(payload, '\n')); err != nil {
		return nil, nil, err
	}
	return contentKey, epochKey, nil
}

// WriteOwnerOnlyFileAtomic writes data to targetPath atomically with strict 0600 owner-only permissions.
func WriteOwnerOnlyFileAtomic(targetPath string, data []byte) error {
	if dir := filepath.Dir(targetPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return domain.NewError(domain.ErrStorageUnavailable, err.Error())
		}
	}
	tmpPath := targetPath + ".tmp"
	f, openErr := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if openErr != nil {
		return domain.NewError(domain.ErrStorageUnavailable, openErr.Error())
	}
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		return domain.NewError(domain.ErrStorageUnavailable, "failed to persist owner-only file")
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil && runtime.GOOS != "windows" {
		_ = os.Remove(tmpPath)
		return domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	return nil
}
