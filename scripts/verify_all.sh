#!/usr/bin/env bash
set -euo pipefail

cleanup() {
  rm -f agenda agenda-tui agenda-gui
}
trap cleanup EXIT

echo "==> [1/3] Checking Agenda normative specifications, CI workflow contracts & JSON Schema fixtures..."
uv sync --frozen
uv run python scripts/check_specs.py
uv run python scripts/check_ci_workflow.py --self-test
uv run ruff check .
uv run ruff format --check .
uv run pyright

echo "==> [2/3] Verifying Go core, encrypted SQLite store, WASI plugin host, Q1 migration, TUI, and Gio GUI..."
go mod verify
go test -count=1 -race ./...
go build ./cmd/agenda ./cmd/agenda-tui ./cmd/agenda-gui

echo "==> [3/3] Verifying React + Vite + Park UI + Valibot Web client..."
(
  cd web
  npm install --no-audit --no-fund
  npm test
  npm run build
)

echo "PASS: All specification, CI workflow, Go -race, WASI plugin, TUI, Gio GUI, and Web verification gates succeeded."
