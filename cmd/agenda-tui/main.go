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
	dsn := flag.String("db", ":memory:", "Encrypted SQLite store path")
	dark := flag.Bool("dark", false, "Start in low-sensory evening dark theme")
	printOnce := flag.Bool("print-once", false, "Render initial view to stdout and exit")
	flag.Parse()

	st, err := store.Open(*dsn, nil, nil, "linux-host", nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to open store: %v\n", err)
		os.Exit(1)
	}
	defer st.Close()
	st.SeedSyntheticDemo()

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
