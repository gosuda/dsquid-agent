# Dalgona Assistant

**Agenda** is a personal agent built around Dalgona, considered design, and
neurodivergent ergonomics. It helps people capture, plan, start, pause, return,
research and write while retaining control of their time and attention.

This repository contains **normative specifications, specification checks, and
the foundational Go + TUI + Native Gio GUI + React/Vite/Park UI Web
implementation** satisfying the manual core, local encrypted persistence,
Mindful voluntary focus boundaries, and restricted `agentPolicyV1` protocol
adapter contracts. Mobile Android hardware pairing, live third-party Google
OAuth network credentials, WASI guest containment, and longitudinal human
co-design studies remain separate gated release steps ([verification](docs/verification.md)).

## Philosophy

**AI should strengthen human agency and capability.** Agenda helps people pursue
their own purposes while preserving their authority over goals and assistance.
It must not be designed to erode human judgment or manufacture dependence.

Learning support is voluntary. Delegating work and keeping long-term assistive
support are valid choices. The product must remain open to correction and offer
a usable exit with the person's work. Read the [governing philosophy](PHILOSOPHY.md)
and its concrete requirements in the [product contract](docs/spec/product.md).

## Implemented surfaces and architecture

- **Go domain and encrypted SQLite store** (`internal/domain`, `internal/protocol`, `internal/store`):
  Closed version-1 command envelopes, RFC 8785 JCS canonicalization with
  HMAC-SHA-256 keyed replay digests, AES-256-GCM authenticated payload
  encryption before SQLite/WAL writes, 30-day receipt body erasure with minimal
  replay fences (`receipt_body_erased`), tombstoned ID non-reuse, and separate
  task, deadline, work-block, event, and focus-session identities.
- **Human schedule and voluntary Mindful support** (`internal/calendar`, `internal/planning`, `internal/focus`, `internal/support`, `internal/notify`):
  Tagged civil/instant/zoned/floating time kinds, host-bounded recurrence
  expansion, zero-explanation disruption controls (*Make today smaller*,
  *I'm running late*, *Something changed*) that protect recovery blocks,
  monotonic-clock device-owned Mindful sessions with immediate local
  suppression fences on Stop races, reviewed low-input Quiet Rest packs, and
  distinct Quiet scopes.
- **Restricted Dalgona and provider adapters** (`internal/integrations/dalgona`, `internal/integrations/googlecalendar`, `internal/api`):
  `agentPolicyV1` capability negotiation (refusing fallback to stock coding
  daemons), empty-tool execution ceiling, literal-only input validation,
  `PROD-018` requested-involvement modes (`hint`, `critique`,
  `guided_practice`, `finished_artifact`), 24-hour trace home rotation, and
  conditional ETag calendar reconciliation.
- **Three accessible client surfaces** (`internal/tui`, `internal/gui`, `web/`):
  - **TUI** (`cmd/agenda-tui`): Zero-idle-FPS Bubble Tea v2 + Lipgloss v2
    terminal interface with keyboard-complete 4-surface navigation (`Today`,
    `Conversations`, `Plans`, `Library`).
  - **Native desktop GUI** (`cmd/agenda-gui`): Immediate-mode Gio UI
    (`gioui.org`) desktop window with `>= 44dp` pointer targets and headless
    frame verification.
  - **Web client** (`web/`, served by `cmd/agenda`): React + Vite + Park UI
    (`@ark-ui/react`) + Valibot wire validation with WCAG 2.2 AA contrast,
    zero automatic motion, and drag-free keyboard list scheduling.

## Run and verify

Specification checks use Python 3.13 or later and [uv](https://docs.astral.sh/uv/):

```sh
uv sync --frozen
uv run python scripts/check_specs.py
uv run ruff check .
uv run ruff format --check .
uv run pyright
```

Go core, TUI, and native Gio GUI:

```sh
go test -race ./...
go run ./cmd/agenda-tui
go run ./cmd/agenda-gui
go run ./cmd/agenda -addr 127.0.0.1:8480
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

| Question | Contract |
| --- | --- |
| What should the product do? | [Product](docs/spec/product.md) |
| Which component owns a decision? | [Architecture](docs/spec/architecture.md) |
| What can change, and under which preconditions? | [Domain](docs/spec/domain.md) and [protocol](docs/spec/protocol.md) |
| How do calendars and reminders recover? | [Calendar](docs/spec/calendar.md) and [notifications](docs/spec/notifications.md) |
| How does Mindful preserve choice? | [Mindful](docs/spec/mindful.md) and [design](docs/spec/design.md) |
| What reaches models, plugins or providers? | [Privacy](docs/spec/privacy.md), [plugins](docs/spec/plugins.md), [Dalgona integration](docs/spec/dalgona-integration.md) |
| What blocks a release? | [Verification](docs/verification.md) and [roadmap](docs/roadmap.md) |

See [contribution rules](CONTRIBUTING.md), [evidence](docs/sources.md) and
[rights and attribution](NOTICE.md). Implementation advances through the gated
work packages in the roadmap; unavailable external capabilities remain explicit.
