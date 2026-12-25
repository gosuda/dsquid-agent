// Command agenda runs Agenda's authoritative local HTTP server and serves the
// signed React + Vite + Park UI Web client.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/gosuda/dsquid-agent/internal/api"
	"github.com/gosuda/dsquid-agent/internal/integrations/dalgona"
	"github.com/gosuda/dsquid-agent/internal/store"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8480", "Local listen address (never expose unauthenticated)")
	dsn := flag.String("db", "agenda.sqlite", "Encrypted SQLite store path (or :memory:)")
	webDir := flag.String("web-dir", "web/dist", "Built static Web UI bundle path")
	seed := flag.Bool("seed-demo", true, "Seed synthetic neurodivergent-ergonomic demo records when empty")
	flag.Parse()

	token := os.Getenv("AGENDA_OWNER_TOKEN")
	if token == "" {
		token = "agenda-local-dev-token"
	}

	st, err := store.Open(*dsn, nil, nil, "linux-host", nil)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	if *seed {
		if snap, err := st.Snapshot(); err == nil && len(snap.Tasks) == 0 {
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
	fmt.Printf("Agenda host listening on http://%s (epoch %d)\n", *addr, st.ActiveEpoch())
	if err := http.ListenAndServe(*addr, srv.Handler()); err != nil {
		log.Fatalf("server stopped: %v", err)
	}
}
