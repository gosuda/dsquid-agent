// Command agenda-gui launches Agenda's native cross-platform desktop window
// powered by Gio UI (gioui.org).
package main

import (
	"flag"
	"log"
	"os"

	"gioui.org/app"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/gosuda/dsquid-agent/internal/gui"
	"github.com/gosuda/dsquid-agent/internal/integrations/dalgona"
	"github.com/gosuda/dsquid-agent/internal/store"
	"github.com/gosuda/dsquid-agent/internal/theme"
)

func main() {
	dsn := flag.String("db", ":memory:", "Encrypted SQLite store path")
	dark := flag.Bool("dark", false, "Start in low-sensory evening dark theme")
	flag.Parse()

	st, err := store.Open(*dsn, nil, nil, "linux-host", nil)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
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
	ui := gui.NewUI(st, dal, mode)

	go func() {
		var w app.Window
		w.Option(
			app.Title("Agenda · Personal Assistant"),
			app.Size(unit.Dp(1220), unit.Dp(820)),
		)
		var ops op.Ops
		for {
			switch e := w.Event().(type) {
			case app.DestroyEvent:
				_ = st.Close()
				if e.Err != nil {
					log.Fatal(e.Err)
				}
				os.Exit(0)
			case app.FrameEvent:
				gtx := app.NewContext(&ops, e)
				ui.Layout(gtx)
				e.Frame(gtx.Ops)
			}
		}
	}()
	app.Main()
}
