# Dalgona Assistant

**Agenda** is a personal agent built around Dalgona, considered design, and
neurodivergent ergonomics. It helps people capture, plan, start, pause, return,
research and write while retaining control of their time and attention.

This repository contains **normative specifications, specification checks, and
the full Go + WASI Preview1 Plugin Host + TUI + Native Gio GUI +
React/Vite/Park UI Web implementation** covering the manual core, local
encrypted persistence across process restarts, derived human schedule timeline,
`Q1` iCalendar (`.ics`) migration and portable exit archives, `M1` 7-day
authenticated companion reminder bundles, Mindful voluntary focus and `Pause &
Ground` boundaries, `G1` bounded public research-to-brief synthesis, `I1`/`I2`
generation-staged calendar reconciliation, `X1` `wazero` WASI preview1 guest
containment, and restricted `agentPolicyV1` protocol adapter contracts.
Physical Android hardware execution, live third-party Google OAuth network
credentials, and longitudinal human co-design studies remain separate gated
release steps ([verification](docs/verification.md)).

## Philosophy

Agenda is built for **human augmentation**: people remain the authors of their
priorities, plans, capability and relationships; the agent reduces friction,
carries bounded mechanical work and keeps its limits inspectable.

Learning support is voluntary. Delegating work and keeping long-term assistive
support are valid choices. The product must remain open to correction and offer
a usable exit with the person's work. Read the [governing philosophy](PHILOSOPHY.md)
and its concrete requirements in the [product contract](docs/spec/product.md).

## Implemented surfaces and architecture

- **Go domain, encrypted SQLite store, durable keyring, and privacy boundaries** (`internal/domain`, `internal/protocol`, `internal/store`):
  Closed version-1 command envelopes, RFC 8785 JCS canonicalization with
  HMAC-SHA-256 keyed replay digests, AES-256-GCM authenticated payload
  encryption before SQLite/WAL writes, owner-only (`0600`) local keyring
  persistence (`<db>.keys` or `AGENDA_CONTENT_KEY` / `AGENDA_EPOCH_KEY`) with
  durable reload of retired epochs and erasure fences across restarts,
  fail-closed locked-vault guards (`PRV-008`), unlocked in-memory task search
  without plaintext search indexes (`PRV-007`), 10-class storage inventory
  (`PRV-001`), multi-phase scoped erasure preserving independent Library
  artifacts with `source_changed` markers (`PROD-001`, `PRV-004`, `PRV-014`),
  AEAD-authenticated watermarked encrypted backup export, read-only verification rehearsal, and transactional restore with erasure-fence preservation and outbox quarantine (`PRV-017`, `ARC-011`), restart-durable quiet boundaries and atomic monotonic companion bundle revisions (`NOT-010`, `NOT-011`), 7-day content-free local
  diagnostics (`PRV-009`, `PRV-013`), and recurring task series
  materialization (`DOM-005`).
- **Human schedule, iCalendar migration, paired bundles, and voluntary Mindful support** (`internal/calendar`, `internal/schedule`, `internal/planning`, `internal/focus`, `internal/support`, `internal/notify`):
  Tagged civil/instant/zoned/floating time kinds with DST gap/fold disambiguation
  (`CAL-003`), unified human timeline derivation keeping open hours debt-free
  and stale provider windows visibly uncertain (`ARC-006`, `PROD-012`),
  published compatibility matrix (`CAL-001`), side-effect-free RFC 5545 `.ics`
  import previews (`VALARM`, `ATTENDEE`, and `ATTACH` suppressed, `CAL-017`)
  with undoable batch receipts (`DOM-013`), sanitized `Busy` exports and
  complete portable departure archives (`CAL-018`, `PRV-019`) including headless owner-only (`0600`) CLI export flags (`-export-archive`, `-export-ics`), zero-explanation
  disruption controls (*Make today smaller*, *I'm running late*, *Something
  changed*) protecting recovery blocks (`PROD-010`), monotonic device-owned
  Mindful sessions with `Pause & Ground` (`MND-014`) and immediate local
  suppression fences (`MND-012`), reviewed low-input Quiet Rest packs
  (`MND-015`), and 7-day HMAC-signed paired-device schedule bundles (`NOT-011`,
  `NOT-015`).
- **Restricted Dalgona, G1 research broker, provider sync, and X1 WASI plugin host** (`internal/integrations/dalgona`, `internal/integrations/googlecalendar`, `internal/plugins`, `internal/api`):
  `agentPolicyV1` capability negotiation, empty-tool execution ceiling,
  `PROD-018` requested-involvement modes (`hint`, `critique`,
  `guided_practice`, `finished_artifact`), `G1` public HTTPS research broker
  with SSRF private-network/CGNAT/IPv4-mapped-IPv6 blocking, prompt-injection
  neutralization, and non-fabricated unavailable-source reporting (`PROD-014`,
  `DAL-008`), generation-staged Google Calendar full refresh with 404/403
  anti-deletion guards (`CAL-015`) and zero-reason decline RSVP (`PRV-006`),
  `wazero`-backed WASI preview1 sandboxed proposal plugins (`PLG-001`,
  `PLG-004`, `PLG-007`, `PLG-010`), and authenticated local HTTP routes
  (`/api/v1/capabilities`, `/api/v1/snapshot`, `/api/v1/schedule/timeline`,
  `/api/v1/commands`, `/api/v1/assist`, `/api/v1/research`,
  `/api/v1/schedule/import-preview`, `/api/v1/schedule/import-commit`,
  `/api/v1/schedule/import-undo`, `/api/v1/schedule/export.ics`,
  `/api/v1/archive/export`, `/api/v1/erasure`, `/api/v1/backups/export`,
  `/api/v1/backups/verify`, `/api/v1/backups/restore`,
  `/api/v1/bundles/issue`, `/api/v1/plugins`, `/api/v1/plugins/invoke`, and
  `/api/v1/diagnostics`).
- **Three accessible client surfaces** (`internal/tui`, `internal/gui`, `web/`):
  - **TUI** (`cmd/agenda-tui`): Zero-idle-FPS Bubble Tea v2 + Lipgloss v2
    terminal interface with invariant 4-surface navigation (`UX-001`), unlocked
    in-memory task filter (`/`), no-shame task `Start`/`Pause`/`Drop`/`Restore` (`s`/`P`/`D`/`x`), resumption checkpoints (`C`), drag-free keyboard block shifts and protected recovery buffers (`-`/`+`/`N`/`U`), goal transitions (`G`), zero-reason attendee RSVP (`y`), `Pause & Ground`
    (`z`), `G1` public research synthesis (`R`), sandboxed WASI preview1 pacing
    proposals (`w`), explicit accommodation memory authoring and forgetting (`M`/`F`), compatibility/bundle/backup/restore/erasure inspector (`b`/`B`/`L`/`E`), and
    `.ics` import/export rehearsal (`p`/`e`).
  - **Native desktop GUI** (`cmd/agenda-gui`): Immediate-mode Gio UI
    (`gioui.org`) desktop window with `>= 44dp` pointer targets (`UX-014`),
    unlocked in-memory task filtering, non-timer task `Start` plus no-shame `Pause` and `Drop (0 Penalty)`, resumption
    checkpoints, `Pause & Ground`, `G1` public research synthesis, 4-mode *Plans* views (`List`, `Day`, `Week`, `Month`) with drag-free `-15m`/`+15m` block controls and `+ 30m Protected Recovery`, goal retirement/reactivation, live WASI
    pacing plugin execution, zero-reason attendee RSVP cycling, explicit accommodation memory authoring and forgetting, 7-day Android bundle issuance,
    read-only watermarked backup verification and explicit live restoration, scoped erasure, and
    headless frame verification across light and dark modes (`UX-013`).
  - **Web client** (`web/`, served by `cmd/agenda`): React + Vite + Park UI +
    Valibot wire validation with WCAG 2.2 AA contrast, Forced Colors high
    contrast and responsive table reflow containers, zero automatic motion,
    roving-focus WAI-ARIA tabs and modal dialogs, complete Bearer-authenticated Go
    host pairing (`AgendaHostClient` across all 19 `/api/v1/*` routes) with automatic offline standalone core
    fallback, no-shame task `Start`/`Pause`/`Drop`/`Restore`, resumption checkpoints, Mindful *Why now* check-ins, `G1`
    research-to-brief builder, 4-mode *Plans* (`List`, `Day` timeline, `Week` horizon, `Month` overview) with drag-free `-15m`/`+15m` block controls and `+ 30m Protected Recovery`, `X1` WASI pacing proposals, zero-reason attendee
    RSVP, explicit accommodation memory authoring, live `.ics` import/commit/undo/export privacy checks, complete `agenda-archive-v1` departure archive export, watermarked encrypted
    backup read-only verification + explicit live restoration, 7-day content-free diagnostics inspection, and multi-phase scoped erasure receipts.

## Run and verify

Run the unified verification runner across Python specification and CI workflow
checks, Go race tests and binaries, and Web Vitest + Vite builds:

```sh
./scripts/verify_all.sh
```

`scripts/ci-specs-extended.yml` defines the SHA-pinned, SHA-256-verified
`ubuntu-24.04` GitHub Actions workflow (`spec-contracts`, `go-test-race` for
`go test -count=1 -race ./...` and `./cmd/agenda*` builds with Linux Gio/Vulkan
headers, and `web-test-and-build` for `npm test && npm run build`), validated on
every pull request by `scripts/check_ci_workflow.py`. Because GitHub restricts
`.github/workflows/*` edits to credentials carrying the `workflow` scope,
activate the extended workflow in `.github/workflows/specs.yml` locally with a
`workflow`-scoped credential:

```sh
cp scripts/ci-specs-extended.yml .github/workflows/specs.yml
git commit -m "ci(actions): activate Go race and Web jobs in specs workflow" .github/workflows/specs.yml
git push
```

Or run each surface individually:

Specification and CI workflow contract checks (Python 3.13 or later and
[uv](https://docs.astral.sh/uv/)):

```sh
uv sync --frozen
uv run python scripts/check_specs.py
uv run python scripts/check_ci_workflow.py --self-test
uv run ruff check .
uv run ruff format --check .
uv run pyright
```

Go core, WASI plugin host, TUI, native Gio GUI, and headless `0600` departure archive / `.ics` CLI exports (pass `-db agenda.sqlite` on
any surface to share the encrypted store via `agenda.sqlite.keys`):

```sh
go test -count=1 -race ./...
go run ./cmd/agenda-tui -db agenda.sqlite
go run ./cmd/agenda-gui -db agenda.sqlite
AGENDA_OWNER_TOKEN="$(openssl rand -hex 32)" go run ./cmd/agenda -addr 127.0.0.1:8480 -db agenda.sqlite
go run ./cmd/agenda -db agenda.sqlite -export-archive departure-archive.json -export-ics busy-schedule.ics -busy-only
```

Web client:

```sh
cd web
npm install
npm test
npm run build
```

## Read the specification

Start with the [specification index](docs/README.md), then read:

| Question | Document |
| --- | --- |
| What should the product do? | [Product](docs/spec/product.md) |
| Which component owns a decision? | [Architecture](docs/spec/architecture.md) |
| What can change, and under which preconditions? | [Domain](docs/spec/domain.md) and [protocol](docs/spec/protocol.md) |
| How do calendars and reminders recover? | [Calendar](docs/spec/calendar.md) and [notifications](docs/spec/notifications.md) |
| How does Mindful preserve choice? | [Mindful](docs/spec/mindful.md) and [design](docs/spec/design.md) |
| What reaches models, plugins or providers? | [Privacy](docs/spec/privacy.md), [plugins](docs/spec/plugins.md), [Dalgona integration](docs/spec/dalgona-integration.md) |
| What blocks a release? | [Verification](docs/verification.md) and [roadmap](docs/roadmap.md) |

See [changelog](CHANGELOG.md), [contribution rules](CONTRIBUTING.md),
[evidence](docs/sources.md) and [rights and attribution](NOTICE.md).
Implementation advances through the gated work packages in the roadmap;
unavailable external capabilities remain explicit.
