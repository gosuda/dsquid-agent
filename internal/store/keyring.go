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

func keyringPathForDSN(dsn string) string {
	cleaned := strings.TrimSpace(dsn)
	cleaned = strings.TrimPrefix(cleaned, "file:")
	if idx := strings.IndexByte(cleaned, '?'); idx >= 0 {
		cleaned = cleaned[:idx]
	}
	return cleaned + ".keys"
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
//  1. Explicit AGENDA_CONTENT_KEY / AGENDA_EPOCH_KEY hex environment overrides.
//  2. Ephemeral random keys when dsn is ":memory:" (or SQLite mode=memory).
//  3. Owner-only (0600) local keyring file "<dsn>.keys" alongside the SQLite file.
func ResolveOrCreateLocalKeyring(dsn, envContentHex, envEpochHex string) ([]byte, []byte, error) {
	var contentKey, epochKey []byte
	var err error

	if strings.TrimSpace(envContentHex) != "" {
		contentKey, err = decode32ByteHexKey("AGENDA_CONTENT_KEY", envContentHex)
		if err != nil {
			return nil, nil, err
		}
	}
	if strings.TrimSpace(envEpochHex) != "" {
		epochKey, err = decode32ByteHexKey("AGENDA_EPOCH_KEY", envEpochHex)
		if err != nil {
			return nil, nil, err
		}
	}
	if len(contentKey) == 32 && len(epochKey) == 32 {
		return contentKey, epochKey, nil
	}

	if isInMemoryDSN(dsn) {
		if len(contentKey) == 0 {
			if contentKey, err = generate32RandomBytes(); err != nil {
				return nil, nil, err
			}
		}
		if len(epochKey) == 0 {
			if epochKey, err = generate32RandomBytes(); err != nil {
				return nil, nil, err
			}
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
		if len(contentKey) == 0 {
			contentKey, err = decode32ByteHexKey("content_key_hex", parsed.ContentKeyHex)
			if err != nil {
				return nil, nil, err
			}
		}
		if len(epochKey) == 0 {
			epochKey, err = decode32ByteHexKey("epoch_key_hex", parsed.EpochKeyHex)
			if err != nil {
				return nil, nil, err
			}
		}
		return contentKey, epochKey, nil
	}
	if !os.IsNotExist(statErr) {
		return nil, nil, domain.NewError(domain.ErrStorageUnavailable, statErr.Error())
	}

	if len(contentKey) == 0 {
		if contentKey, err = generate32RandomBytes(); err != nil {
			return nil, nil, err
		}
	}
	if len(epochKey) == 0 {
		if epochKey, err = generate32RandomBytes(); err != nil {
			return nil, nil, err
		}
	}

	payload, err := json.MarshalIndent(localKeyringFile{
		Version:       1,
		ContentKeyHex: hex.EncodeToString(contentKey),
		EpochKeyHex:   hex.EncodeToString(epochKey),
	}, "", "  ")
	if err != nil {
		return nil, nil, domain.NewError(domain.ErrStorageUnavailable, "failed to encode local keyring")
	}

	if dir := filepath.Dir(keyPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, nil, domain.NewError(domain.ErrStorageUnavailable, err.Error())
		}
	}
	tmpPath := keyPath + ".tmp"
	f, openErr := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if openErr != nil {
		return nil, nil, domain.NewError(domain.ErrStorageUnavailable, openErr.Error())
	}
	_, writeErr := f.Write(append(payload, '\n'))
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		return nil, nil, domain.NewError(domain.ErrStorageUnavailable, "failed to persist local keyring")
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil && runtime.GOOS != "windows" {
		_ = os.Remove(tmpPath)
		return nil, nil, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	if err := os.Rename(tmpPath, keyPath); err != nil {
		_ = os.Remove(tmpPath)
		return nil, nil, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	return contentKey, epochKey, nil
}
