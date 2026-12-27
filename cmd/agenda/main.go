// Command agenda runs Agenda's authoritative local HTTP server, serves the
// signed React + Vite + Park UI Web client, and supports headless owner-only
// (0600) departure archive and sanitized iCalendar (.ics) exports (PROD-006, CAL-018, PRV-019).
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"

	"github.com/gosuda/dsquid-agent/internal/api"
	"github.com/gosuda/dsquid-agent/internal/integrations/dalgona"
	"github.com/gosuda/dsquid-agent/internal/store"
)

func resolveOwnerToken(listenAddr, envToken string) (string, bool, error) {
	host, _, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return "", false, fmt.Errorf("invalid listen address %q: %w", listenAddr, err)
	}
	trimmedHost := strings.TrimSpace(host)
	isLoopback := strings.EqualFold(trimmedHost, "localhost")
	if !isLoopback {
		if ip := net.ParseIP(trimmedHost); ip != nil && ip.IsLoopback() {
			isLoopback = true
		}
	}

	tok := strings.TrimSpace(envToken)
	if tok != "" {
		return tok, false, nil
	}
	if !isLoopback {
		return "", false, fmt.Errorf("refusing non-loopback bind %q without explicit AGENDA_OWNER_TOKEN (ARC-010)", listenAddr)
	}
	buf := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", false, fmt.Errorf("generate ephemeral owner token: %w", err)
	}
	return hex.EncodeToString(buf), true, nil
}

// persistEphemeralOwnerTokenFile writes an ephemeral loopback owner token to an
// owner-only (0600) handoff file so local Web clients can pair without dumping
// raw Bearer tokens into world-readable stdout logs (ARC-010, PRV-013).
func persistEphemeralOwnerTokenFile(dsn, token string) (string, bool, error) {
	basePath, inMem := store.CleanDSNBasePath(dsn)
	if !inMem && basePath != "" {
		tokenPath := basePath + ".owner-token"
		if err := store.WriteOwnerOnlyFileAtomic(tokenPath, []byte(token+"\n")); err != nil {
			return "", false, err
		}
		return tokenPath, false, nil
	}

	f, err := os.CreateTemp("", "agenda-owner-*.owner-token")
	if err != nil {
		return "", false, err
	}
	tmpPath := f.Name()
	if runtime.GOOS != "windows" {
		if chmodErr := f.Chmod(0o600); chmodErr != nil {
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return "", false, chmodErr
		}
	}
	if _, writeErr := f.WriteString(token + "\n"); writeErr != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", false, writeErr
	}
	if closeErr := f.Close(); closeErr != nil {
		_ = os.Remove(tmpPath)
		return "", false, closeErr
	}
	return tmpPath, true, nil
}

// runHeadlessPortabilityExport writes an owner-only (0600) JSON departure archive
// and/or RFC 5545 .ics export when requested via CLI flags without binding a port
// or exposing live credentials (PROD-006, CAL-018, PRV-013, PRV-019).
func runHeadlessPortabilityExport(st *store.Store, archivePath, icsPath string, busyOnly bool, out io.Writer) (bool, error) {
	archDest := strings.TrimSpace(archivePath)
	icsDest := strings.TrimSpace(icsPath)
	if archDest == "" && icsDest == "" {
		return false, nil
	}
	arch, err := st.BuildPortableArchive(busyOnly)
	if err != nil {
		return true, fmt.Errorf("build portable archive: %w", err)
	}
	if archDest != "" {
		encoded, mErr := json.MarshalIndent(arch, "", "  ")
		if mErr != nil {
			return true, fmt.Errorf("encode portable archive: %w", mErr)
		}
		encoded = append(encoded, '\n')
		if wErr := store.WriteOwnerOnlyFileAtomic(archDest, encoded); wErr != nil {
			return true, fmt.Errorf("write portable archive %q: %w", archDest, wErr)
		}
		_, _ = fmt.Fprintf(out, "Exported portable departure archive (%s · live_secrets_included=%v · quarantined_effects=%d) to %s\n",
			arch.ArchiveFormatVersion, arch.LiveSecretsIncluded, arch.QuarantinedEffects, archDest)
	}
	if icsDest != "" {
		if wErr := store.WriteOwnerOnlyFileAtomic(icsDest, []byte(arch.ICSExport.ICSContent)); wErr != nil {
			return true, fmt.Errorf("write iCalendar export %q: %w", icsDest, wErr)
		}
		rep := arch.ICSExport.FidelityReport
		_, _ = fmt.Fprintf(out, "Exported iCalendar (.ics) schedule (busy_only=%v · events=%d · private_prep_excluded=%d · recovery_excluded=%d) to %s\n",
			busyOnly, rep.ExportedEvents, rep.ExcludedPrivatePrepCount, rep.ExcludedRecoveryBlockCount, icsDest)
	}
	return true, nil
}

func shouldAutoSeedWorkspace(seedFlag, seedExplicit bool, exportArchive, exportICS string) bool {
	if !seedFlag {
		return false
	}
	hasHeadlessExport := strings.TrimSpace(exportArchive) != "" || strings.TrimSpace(exportICS) != ""
	if hasHeadlessExport && !seedExplicit {
		return false
	}
	return true
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8480", "Local listen address (non-loopback requires explicit AGENDA_OWNER_TOKEN)")
	dsn := flag.String("db", "agenda.sqlite", "Encrypted SQLite store path (or :memory:)")
	webDir := flag.String("web-dir", "web/dist", "Built static Web UI bundle path")
	seed := flag.Bool("seed-demo", true, "Seed synthetic neurodivergent-ergonomic demo records when empty")
	exportArchive := flag.String("export-archive", "", "Write complete 0600 JSON departure archive to path and exit (PRV-019)")
	exportICS := flag.String("export-ics", "", "Write 0600 RFC 5545 .ics calendar export to path and exit (CAL-018)")
	busyOnly := flag.Bool("busy-only", true, "Sanitize exported .ics appointments as generic Busy blocks (UX-011)")
	flag.Parse()

	seedExplicit := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "seed-demo" {
			seedExplicit = true
		}
	})

	contentKey, epochKey, err := store.ResolveOrCreateLocalKeyring(*dsn, os.Getenv("AGENDA_CONTENT_KEY"), os.Getenv("AGENDA_EPOCH_KEY"))
	if err != nil {
		log.Fatalf("resolve keyring: %v", err)
	}

	st, err := store.Open(*dsn, contentKey, epochKey, "linux-host", nil)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	if shouldAutoSeedWorkspace(*seed, seedExplicit, *exportArchive, *exportICS) {
		if fresh, err := st.IsFreshEmptyWorkspace(); err == nil && fresh {
			st.SeedSyntheticDemo()
		}
	}

	if exported, expErr := runHeadlessPortabilityExport(st, *exportArchive, *exportICS, *busyOnly, os.Stdout); exported {
		if expErr != nil {
			log.Fatal(expErr)
		}
		return
	}

	token, generatedEphemeral, err := resolveOwnerToken(*addr, os.Getenv("AGENDA_OWNER_TOKEN"))
	if err != nil {
		log.Fatal(err)
	}

	dal := dalgona.NewAdapter("")
	_ = dal.Negotiate(dalgona.Capabilities{
		NativeProtocol: "1",
		DeliveryMode:   "ordered-v1",
		Features:       map[string]bool{"agentPolicyV1": true},
	})

	srv := api.NewServer(st, dal, token, *webDir)
	if generatedEphemeral {
		tokenPath, cleanupOnExit, pErr := persistEphemeralOwnerTokenFile(*dsn, token)
		if pErr != nil {
			log.Fatalf("persist ephemeral owner token file: %v", pErr)
		}
		if cleanupOnExit {
			defer func() { _ = os.Remove(tokenPath) }()
		}
		fmt.Printf("Agenda host listening on http://%s (epoch %d · local 0600 owner token file: %s)\n", *addr, st.ActiveEpoch(), tokenPath)
	} else {
		fmt.Printf("Agenda host listening on http://%s (epoch %d)\n", *addr, st.ActiveEpoch())
	}
	if err := http.ListenAndServe(*addr, srv.Handler()); err != nil {
		log.Fatalf("server stopped: %v", err)
	}
}
