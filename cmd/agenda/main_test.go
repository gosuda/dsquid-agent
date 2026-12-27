package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gosuda/dsquid-agent/internal/store"
)

func TestResolveOwnerTokenEnforcesLoopbackAndRandomness(t *testing.T) {
	// Non-loopback without AGENDA_OWNER_TOKEN must be refused (ARC-010)
	for _, addr := range []string{"0.0.0.0:8480", "[::]:8480", "192.168.1.25:8480", ":8480"} {
		if _, _, err := resolveOwnerToken(addr, ""); err == nil {
			t.Fatalf("expected non-loopback bind %q without AGENDA_OWNER_TOKEN to be refused", addr)
		}
	}

	// Non-loopback WITH explicit AGENDA_OWNER_TOKEN is allowed
	tok, ephem, err := resolveOwnerToken("0.0.0.0:8480", "explicit-owner-secret-token")
	if err != nil || ephem || tok != "explicit-owner-secret-token" {
		t.Fatalf("unexpected explicit non-loopback result: tok=%q ephem=%v err=%v", tok, ephem, err)
	}

	// Loopback without AGENDA_OWNER_TOKEN generates distinct 64-hex-char cryptographic tokens
	t1, ephem1, err1 := resolveOwnerToken("127.0.0.1:8480", "")
	t2, ephem2, err2 := resolveOwnerToken("localhost:8480", "")
	if err1 != nil || err2 != nil || !ephem1 || !ephem2 {
		t.Fatalf("expected ephemeral loopback tokens: err1=%v err2=%v ephem1=%v ephem2=%v", err1, err2, ephem1, ephem2)
	}
	if len(t1) != 64 || len(t2) != 64 || t1 == t2 {
		t.Fatalf("expected unique 256-bit hex tokens, got %q and %q", t1, t2)
	}
}

func TestPersistEphemeralOwnerTokenFileOwnerOnlyPermissions(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "vault.sqlite")
	tok, _, err := resolveOwnerToken("127.0.0.1:8480", "")
	if err != nil {
		t.Fatalf("resolve token: %v", err)
	}

	path, cleanup, err := persistEphemeralOwnerTokenFile(dbPath, tok)
	if err != nil || cleanup {
		t.Fatalf("persist file-backed token file: cleanup=%v err=%v", cleanup, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat token file: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on %s, got %04o", path, info.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(raw)) != tok {
		t.Fatalf("expected persisted token match, err=%v", err)
	}

	memPath, memCleanup, err := persistEphemeralOwnerTokenFile(":memory:", tok)
	if err != nil || !memCleanup {
		t.Fatalf("persist in-memory token file: cleanup=%v err=%v", memCleanup, err)
	}
	defer func() { _ = os.Remove(memPath) }()
	memInfo, err := os.Stat(memPath)
	if err != nil {
		t.Fatalf("stat in-memory token file: %v", err)
	}
	if runtime.GOOS != "windows" && memInfo.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on temp token file, got %04o", memInfo.Mode().Perm())
	}
}

func TestHeadlessPortabilityExportWritesOwnerOnlyArchiveAndSanitizedICS(t *testing.T) {
	// Implicit -seed-demo default MUST NOT mutate an empty store during headless export unless explicitly passed
	if shouldAutoSeedWorkspace(true, false, "archive.json", "") || shouldAutoSeedWorkspace(true, false, "", "out.ics") {
		t.Fatal("expected headless export without explicit -seed-demo not to auto-seed empty workspace")
	}
	if !shouldAutoSeedWorkspace(true, true, "archive.json", "") || !shouldAutoSeedWorkspace(true, false, "", "") {
		t.Fatal("expected server startup or explicit -seed-demo to allow auto-seeding")
	}

	st, err := store.Open(":memory:", nil, nil, "linux-host", nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	st.SeedSyntheticDemo()

	var noopOut bytes.Buffer
	if ran, err := runHeadlessPortabilityExport(st, "", "", true, &noopOut); ran || err != nil {
		t.Fatalf("expected no-op when export flags are empty, got ran=%v err=%v", ran, err)
	}

	tmpDir := t.TempDir()
	archPath := filepath.Join(tmpDir, "departure-archive.json")
	icsPath := filepath.Join(tmpDir, "sanitized-busy.ics")
	var out bytes.Buffer
	ran, err := runHeadlessPortabilityExport(st, archPath, icsPath, true, &out)
	if !ran || err != nil {
		t.Fatalf("expected headless portability export to succeed, got ran=%v err=%v", ran, err)
	}

	for _, p := range []string{archPath, icsPath} {
		info, statErr := os.Stat(p)
		if statErr != nil {
			t.Fatalf("stat %s: %v", p, statErr)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 owner-only mode on %s, got %04o", p, info.Mode().Perm())
		}
	}

	rawArch, err := os.ReadFile(archPath)
	if err != nil {
		t.Fatalf("read archive: %v", err)
	}
	var parsed store.PortableArchive
	if err := json.Unmarshal(rawArch, &parsed); err != nil {
		t.Fatalf("unmarshal archive JSON: %v", err)
	}
	if parsed.ArchiveFormatVersion != "agenda-archive-v1" || parsed.LiveSecretsIncluded || len(parsed.Snapshot.Tasks) == 0 {
		t.Fatalf("unexpected portable archive content: %+v", parsed)
	}

	rawICS, err := os.ReadFile(icsPath)
	if err != nil {
		t.Fatalf("read ics: %v", err)
	}
	icsStr := string(rawICS)
	if !strings.Contains(icsStr, "SUMMARY:Busy") || strings.Contains(icsStr, "Camera optional") {
		t.Fatalf("expected sanitized Busy .ics stripping private prep notes, got:\n%s", icsStr)
	}
}
