# Changelog

All notable changes to **Agenda** (`gosuda/dsquid-agent`) are documented in this
file. Release readiness remains governed by [verification](docs/verification.md)
(`PROD-015`).

## [v0.2.0] - 2026-12-27 (Portability, Zero-Reason RSVP, Watermarked Restore & Drag-Free Parity Pre-Release)

Pre-release advancing Agenda from foundational `v0.1.0` to full cross-surface
parity across the Go Store, headless CLI, Bubble Tea TUI, native Gio desktop
GUI, and React/Vite/Park UI/Valibot Web client: zero-reason attendee RSVP,
AEAD-authenticated watermarked backup rehearsal and live restoration, headless
owner-only (`0600`) departure archive and `.ics` CLI exports, hardened store
mutation preconditions and intervals, no-shame task `Pause` and `Drop`,
drag-free schedule rescheduling across 4 *Plans* views, and complete 19-route
Web host API coverage.

### Release gate status (`PROD-015`)

- **Verified in automated suites**: Specification contract & CI workflow checks
  (`scripts/check_specs.py`, `scripts/check_ci_workflow.py --self-test`, `ruff`,
  `pyright`), Go race-detector & binary suites (`CGO_ENABLED=1 go test -count=1
  -race ./...` across all 19 Go packages plus `./cmd/agenda`,
  `./cmd/agenda-tui`, and `./cmd/agenda-gui` builds), and Web Vitest +
  TypeScript/Vite production builds (`13/13` Vitest tests).
- **Open pre-GA release gates**: Physical Android companion hardware execution,
  live third-party Google Calendar OAuth credentials, and compensated human
  co-design studies ([verification](docs/verification.md)). No clinical efficacy
  is claimed (`MND-017`).

### Added & hardened since `v0.1.0`

- **Zero-reason Attendee RSVP & Google Calendar outbox staging** (`CAL-007`,
  `CAL-008`, `PRV-006`):
  - Closed `event.rsvp` v1 envelope schema accepting `accepted`, `tentative`, or
    `declined` without reason or comment fields so declining an invitation never
    requires or fabricates a personal or health justification.
  - Refuses moving foreign-organized external appointments (`authority_denied`),
    keeps native calendar RSVPs free of implicit outgoing email, queues
    `google_calendar.rsvp` outbox effects on provider-synced invitations, and
    wires attendee RSVP controls across TUI (`y`), Gio GUI (`Cycle RSVP (0
    Reason)`), and Web (`Attendee RSVP` selector).
- **AEAD-authenticated watermarked encrypted backup verification & restore**
  (`PRV-017`, `ARC-011`):
  - Binds canonical outer backup metadata (`BackupID`, `OwnerEpoch`,
    `ErasureWatermark`, `ExpiresAt`) as AES-256-GCM AAD so tampered headers,
    retired epochs, expired snapshots, and pre-erasure backups fail closed and
    remain quarantined.
  - Separates side-effect-free read-only verification rehearsal (`POST
    /api/v1/backups/verify`, `VerifyManagedBackupPreview`) from live
    transactional restoration (`POST /api/v1/backups/restore`,
    `RestoreManagedBackup`), preserving erasure fences and tombstones, `.ics`
    duplicate fingerprints and undo batches, and device `quiet_policy` while
    quarantining pending outbox writes and surfacing structured quarantine
    reasons across TUI (`B` / `L`), Gio GUI, and Web.
- **Headless `0600` CLI portability exports & complete departure archives**
  (`PROD-006`, `CAL-018`, `PRV-013`, `PRV-019`):
  - Added `-export-archive <path>`, `-export-ics <path>`, and `-busy-only` flags
    to `cmd/agenda` to write atomic owner-only (`0600`) `agenda-archive-v1` JSON
    departure archives (excluding live tokens/secrets) and sanitized RFC 5545
    `Busy` `.ics` schedules without binding a network port or implicitly seeding
    empty vaults unless `-seed-demo` is explicitly passed.
- **Store mutation precondition, interval & restart-durability hardening**
  (`API-002`, `CAL-003`, `PROD-001`, `PROD-014`, `NOT-010`, `NOT-011`):
  - Enforced `domain.ValidateEventInterval` and closed enum validation on
    `event.create`, `event.move`, and `block.create`, plus optimistic `absent`
    vs. `revision` concurrency preconditions on `checkpoint.save`,
    `artifact.save`, `memory.save`, and `priority.reject`.
  - Preserved omitted checkpoint fields and cited `G1` research brief provenance
    (`Citations`, `UnresolvedQuestions`, `Assumptions`, `SourceChanged`,
    `OriginThreadID`, and `Involvement`) across partial revisioned updates,
    persisted encrypted `quiet_policy` across SQLite restarts, and serialized
    shared-DB `bundle_revision` allocation under `BEGIN IMMEDIATE`.
- **No-shame task lifecycle, drag-free *Plans* views & complete 19-route Web API
  parity** (`DOM-004`, `DOM-006`, `PROD-008`, `PRV-002`, `PRV-009`, `UX-002`,
  `UX-005`):
  - Delivered explicit task `Pause` (`task.pause`) and `Drop (0 Penalty)`
    (`task.drop`, restorable anytime via `task.restore`), drag-free `-15m` /
    `+15m` schedule block shifting (`block.move` preserving `Z` and `±HH:MM`
    offsets while keeping pinned preparation and protected recovery buffers
    anchored), `+ 30m Protected Recovery` creation, work-block unscheduling
    (`block.delete` leaving tasks and deadlines intact), 4-mode *Plans* views
    (`List`, instant-ordered `Day` timeline, `Week` horizon, and `Month`
    overview) with active-only deadline counts, and explicit user-authored
    accommodation memory saving/forgetting across TUI, Gio GUI, and Web.
  - Wired `fetchCapabilities`, `fetchTimeline`, `exportPortableArchive`,
    `fetchPlugins`, and `fetchDiagnostics` in `AgendaHostClient`, completing
    Bearer-authenticated Web pairing across all 19 `/api/v1/*` routes alongside
    offline standalone Manual Core fallback.

### `v0.2.0` CLI & surface quick-reference updates

- **Headless `0600` departure archive & `.ics` export** (`cmd/agenda`):
  `-busy-only` defaults to `true` (pass `-busy-only=false` to retain full public
  event titles instead of generic `Busy` blocks). Headless export leaves empty
  databases untouched unless `-seed-demo` is explicitly supplied:
  ```sh
  go build -o agenda ./cmd/agenda

  # Export an existing persistent vault (0600 JSON archive + Busy .ics)
  ./agenda -db agenda.sqlite \
    -export-archive departure-archive.json \
    -export-ics busy-schedule.ics

  # Full event titles (.ics) or one-shot synthetic demo export on a fresh path
  ./agenda -db agenda.sqlite -export-ics full-schedule.ics -busy-only=false
  ./agenda -db demo.sqlite -seed-demo -export-archive demo-archive.json
  ```
- **Expanded `cmd/agenda-tui` keyboard controls**: `P` pauses an active task and
  `D` drops a task with zero penalty (`x` / `Enter` restores or completes); `-`
  / `+` shift flexible schedule blocks by 15 minutes without moving pinned or
  protected buffers; `N` adds a 30-minute protected recovery buffer; `U`
  unschedules a work block without deleting its task; `v` switches *Plans*
  between `List`, `Day`, `Week`, and `Month`; `G` transitions goals without
  streak penalties; `y` cycles zero-reason attendee RSVP; `M` / `F` save or
  forget explicit accommodation memories; `B` / `L` run read-only watermarked
  backup verification or live quarantined backup restoration.
- **Expanded `cmd/agenda-gui` desktop controls**: `>= 44dp` buttons for task
  `Pause`, `Drop (0 Penalty)`, and `Restore`; *Plans* view pills (`List`, `Day`,
  `Week`, `Month`), `-15m` / `+15m` drag-free block shifts, `+ 30m Protected
  Recovery`, `Unschedule`, `Cycle RSVP (0 Reason)`, and goal
  retire/reactivate; *Library* explicit memory `Save Fact` / `Forget Fact`,
  `Preview Departure Archive`, `Verify Watermarked Backup`, and `Restore Backup
  (Quarantine Outbox)`.
- **Expanded `web/` client controls**: Task `Pause`, `Drop (0 Penalty)`, and
  `Restore` on *Today*; `Attendee RSVP` zero-reason selector; `LIST` / `DAY`
  (instant-sorted timeline) / `WEEK` / `MONTH` *Plans* views with `-15m` / `+15m`
  drag-free controls, `+ 30m Protected Recovery`, and `Unschedule`; and
  *Library* `Remember Accommodation Fact`, `Export Complete Departure Archive`,
  `Verify Watermarked Backup`, `Restore Verified Backup (Quarantines Outbox)`,
  and `Inspect Local Diagnostics`.

## [v0.1.0] - 2026-12-26 (Initial Foundational Pre-Release)

Initial full-stack foundational pre-release implementing Agenda's
neurodivergent-ergonomic manual core, AES-256-GCM encrypted SQLite persistence
with owner-only (`0600`) keyrings, derived human schedule timeline, `Q1` RFC
5545 iCalendar migration, `M1` 7-day HMAC-signed companion bundles, voluntary
Mindful focus and `Pause & Ground` boundaries, `G1` SSRF/injection-fenced public
research synthesis, `X1` `wazero` WASI preview1 sandboxed proposal plugins, and
accessible TUI, native Gio desktop GUI, and React/Vite/Valibot Web surfaces.

### Release gate status (`PROD-015`)

- **Verified in automated suites**: Specification contract & fixture checks
  (`scripts/check_specs.py`, `scripts/check_ci_workflow.py`, `ruff`, `pyright`),
  Go race-detector & binary suites (`CGO_ENABLED=1 go test -count=1 -race ./...`
  across all 19 Go packages), and Web Vitest + TypeScript/Vite production builds
  (`10/10` Vitest suites).
- **Open pre-GA release gates**: Physical Android companion hardware execution,
  live third-party Google Calendar OAuth credentials, and compensated human
  co-design studies ([verification](docs/verification.md)). No clinical efficacy
  is claimed (`MND-017`).

### Highlights

- **Encrypted local vault & restart-persistent privacy fences**
  (`internal/domain`, `internal/protocol`, `internal/store`):
  - Closed v1 command envelopes with RFC 8785 JCS canonicalization and keyed
    HMAC-SHA-256 replay digests (`API-002`).
  - AES-256-GCM authenticated payload encryption before SQLite/WAL writes,
    durable `0600` `<db>.keys` local keyring (or explicit `AGENDA_CONTENT_KEY` +
    `AGENDA_EPOCH_KEY` pairs), `0600` `<db>.owner-token` loopback handoff files,
    and fail-closed reload of retired key epochs and `erasure_fences` across
    process restarts (`PRV-007`, `PRV-008`, `PRV-012`, `PRV-014`).
  - Multi-phase scoped erasure preserving accepted Library artifacts with
    `source_changed` provenance markers (`PROD-001`, `PRV-004`), watermarked
    encrypted backups (`PRV-017`), and portable departure archives (`PRV-019`).
- **Human schedule, `.ics` migration, Mindful focus & WASI sandbox**
  (`internal/calendar`, `internal/schedule`, `internal/planning`,
  `internal/focus`, `internal/support`, `internal/notify`, `internal/plugins`,
  `internal/integrations/*`):
  - Tagged civil/instant/zoned/floating time semantics with explicit DST gap and
    fold disambiguation (`CAL-003`), zero-explanation disruption replanning
    (*Make today smaller*, *I'm running late*, *Something changed*) protecting
    recovery blocks (`PROD-010`), side-effect-free `.ics` import previews with
    undoable batch receipts (`CAL-017`, `DOM-013`), and sanitized `Busy` exports
    (`CAL-018`, `UX-011`).
  - Voluntary monotonic Mindful sessions where starting a task never auto-starts
    a focus timer (`DOM-004`, `PROD-013`), atomic `Pause & Ground` handoff to
    low-input Quiet Rest packs (`MND-014`, `MND-015`), 7-day HMAC-signed
    companion schedule bundles (`NOT-011`, `NOT-015`), `G1` public HTTPS
    research broker with SSRF and prompt-injection defenses (`PROD-014`,
    `DAL-008`), and `wazero` WASI preview1 guest containment (`PLG-001`,
    `PLG-004`, `PLG-007`, `PLG-010`).
- **Accessible TUI, Native Gio GUI & Web parity** (`internal/tui`,
  `internal/gui`, `web/`):
  - Invariant 4-surface navigation (*Today*, *Conversations*, *Plans*,
    *Library*) with deterministic `rowid` spatial stability across edits
    (`UX-001`), WCAG 2.2 AA contrast, Forced Colors high-contrast support,
    `prefers-reduced-motion`, `>= 44px`/`44dp` coarse pointer targets
    (`UX-014`), zero automatic motion, and zero streak or overdue debt counters.

### Build & usage instructions

#### Prerequisites

- **Go**: `1.26` or later (`CGO_ENABLED=1` for `-race` and native Gio desktop
  builds).
- **Linux desktop headers** (for `cmd/agenda-gui` on Debian/Ubuntu):
  ```sh
  sudo apt-get update && sudo apt-get install -y --no-install-recommends \
    gcc pkg-config libegl-dev libgles-dev libvulkan-dev libwayland-dev \
    libx11-dev libx11-xcb-dev libxkbcommon-dev libxkbcommon-x11-dev \
    libxcursor-dev libxfixes-dev
  ```
- **Node.js**: `22` or later (for `web/`).
- **Python**: `3.13` or later with [`uv`](https://docs.astral.sh/uv/) (for
  specification and CI workflow checks).

#### 1. `cmd/agenda` — Authenticated local HTTP host & Web API server

Builds and runs the loopback-bound Go owner host (`ARC-010`). Flags: `-addr`
(default `127.0.0.1:8480`; non-loopback requires `AGENDA_OWNER_TOKEN`), `-db`
(default `agenda.sqlite`, or `:memory:`), `-web-dir` (default `web/dist`), and
`-seed-demo` (default `true`; pass `-seed-demo=false` for an empty vault). When
`AGENDA_OWNER_TOKEN` is omitted on loopback, `agenda` writes an owner-only
(`0600`) `<db>.owner-token` handoff file without printing raw Bearer secrets to
stdout (`PRV-013`).

```sh
go build -o agenda ./cmd/agenda

# Option A: Explicit owner token
AGENDA_OWNER_TOKEN="$(openssl rand -hex 32)" ./agenda -addr 127.0.0.1:8480 -db agenda.sqlite

# Option B: Auto-generated 0600 handoff file (agenda.sqlite.owner-token)
./agenda -addr 127.0.0.1:8480 -db agenda.sqlite -seed-demo=false
```

#### 2. `cmd/agenda-tui` — Zero-idle-FPS Bubble Tea v2 terminal workspace

Builds and runs the keyboard-driven terminal surface. Flags: `-db` (default
`:memory:`; pass `-db agenda.sqlite` to share the persistent vault via `0600`
`agenda.sqlite.keys`), `-dark` (start in low-sensory dark mode), `-seed-demo`
(default `true`), and `-print-once` (render initial frame to stdout and exit):

```sh
go build -o agenda-tui ./cmd/agenda-tui
./agenda-tui -db agenda.sqlite
```

Key bindings: `1`–`4` or `Tab` switch *Today* / *Conversations* / *Plans* /
*Library*; `j` / `k` or arrow keys move selection; `c` captures a task verbatim;
`s` starts the selected task without starting a timer; `x` or `Enter` completes
or restores a task (or accepts a pending replan proposal in *Plans*); `/`
filters unlocked tasks in memory; `C` records a resumption checkpoint; `f`
starts or pauses voluntary Mindful focus, `z` triggers `Pause & Ground`, and `!`
triggers unconditional local stop; `m` / `l` / `g` propose zero-explanation
disruption replans; `R` synthesizes a `G1` research brief; `w` invokes the WASI
preview1 pacing plugin; `p` / `e` previews `.ics` imports or exports sanitized
`Busy` calendars; `b` / `E` inspects 7-day bundles or runs scoped erasure; `t` /
`d` toggle theme and density; `q` quits.

#### 3. `cmd/agenda-gui` — Native Gio desktop GUI

Builds and launches the immediate-mode native desktop window (`>= 44dp` targets,
light/dark token toggle, unlocked task search, non-timer `Start`, resumption
checkpoints, `Pause & Ground`, `G1` research synthesis, WASI pacing proposals,
7-day companion bundles, and scoped erasure). Flags: `-db` (default `:memory:`;
pass `-db agenda.sqlite` for shared persistent storage), `-dark`, and
`-seed-demo`:

```sh
CGO_ENABLED=1 go build -o agenda-gui ./cmd/agenda-gui
./agenda-gui -db agenda.sqlite
```

#### 4. `web/` — React + Vite + Park UI + Valibot Web client

Runs standalone in offline Manual Core mode or pairs live over loopback with
`cmd/agenda` via **Pair Local Go Host** (paste the token from
`AGENDA_OWNER_TOKEN` or `agenda.sqlite.owner-token`, and set **Local Host Base
URL** to `http://127.0.0.1:8480` during split Vite development):

```sh
cd web
npm install
npm test
npm run build

# Development server (http://127.0.0.1:5173)
npm run dev
```

When `web/dist` is built, `cmd/agenda` serves the production Web bundle directly
from `http://127.0.0.1:8480`.

#### Full verification suite

```sh
./scripts/verify_all.sh
```
