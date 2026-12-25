// Command agenda-tui runs Agenda's zero-idle-FPS terminal interface.
package main

import (
	"flag"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"
	"github.com/gosuda/dsquid-agent/internal/integrations/dalgona"
	"github.com/gosuda/dsquid-agent/internal/store"
	"github.com/gosuda/dsquid-agent/internal/theme"
	"github.com/gosuda/dsquid-agent/internal/tui"
)

func main() {
	dsn := flag.String("db", ":memory:", "Encrypted SQLite store path (use agenda.sqlite to share persistent state)")
	dark := flag.Bool("dark", false, "Start in low-sensory evening dark theme")
	seed := flag.Bool("seed-demo", true, "Seed synthetic neurodivergent-ergonomic demo records when empty")
	printOnce := flag.Bool("print-once", false, "Render initial view to stdout and exit")
	flag.Parse()

	contentKey, epochKey, err := store.ResolveOrCreateLocalKeyring(*dsn, os.Getenv("AGENDA_CONTENT_KEY"), os.Getenv("AGENDA_EPOCH_KEY"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to resolve keyring: %v\n", err)
		os.Exit(1)
	}

	st, err := store.Open(*dsn, contentKey, epochKey, "linux-host", nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to open store: %v\n", err)
		os.Exit(1)
	}
	defer st.Close()

	if *seed {
		if snap, err := st.Snapshot(); err == nil && len(snap.Tasks) == 0 && len(snap.Events) == 0 {
			st.SeedSyntheticDemo()
		}
	}

	dal := dalgona.NewAdapter("")
	_ = dal.Negotiate(dalgona.Capabilities{
		NativeProtocol: "1",
		DeliveryMode:   "ordered-v1",
		Features:       map[string]bool{"agentPolicyV1": true},
	})

	mode := theme.ModeLight
	if *dark {
		mode = theme.ModeDark
	}
	m := tui.New(st, dal, mode)
	if *printOnce {
		fmt.Println(m.RenderString())
		return
	}

	p := tea.NewProgram(m)
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "TUI exited with error: %v\n", err)
		os.Exit(1)
	}
}
