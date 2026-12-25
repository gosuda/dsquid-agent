// Command agenda runs Agenda's authoritative local HTTP server and serves the
// signed React + Vite + Park UI Web client.
package main

import (
	"crypto/rand"
	"encoding/hex"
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

func main() {
	addr := flag.String("addr", "127.0.0.1:8480", "Local listen address (non-loopback requires explicit AGENDA_OWNER_TOKEN)")
	dsn := flag.String("db", "agenda.sqlite", "Encrypted SQLite store path (or :memory:)")
	webDir := flag.String("web-dir", "web/dist", "Built static Web UI bundle path")
	seed := flag.Bool("seed-demo", true, "Seed synthetic neurodivergent-ergonomic demo records when empty")
	flag.Parse()

	token, generatedEphemeral, err := resolveOwnerToken(*addr, os.Getenv("AGENDA_OWNER_TOKEN"))
	if err != nil {
		log.Fatal(err)
	}

	contentKey, epochKey, err := store.ResolveOrCreateLocalKeyring(*dsn, os.Getenv("AGENDA_CONTENT_KEY"), os.Getenv("AGENDA_EPOCH_KEY"))
	if err != nil {
		log.Fatalf("resolve keyring: %v", err)
	}

	st, err := store.Open(*dsn, contentKey, epochKey, "linux-host", nil)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	if *seed {
		if fresh, err := st.IsFreshEmptyWorkspace(); err == nil && fresh {
			st.SeedSyntheticDemo()
		}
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
