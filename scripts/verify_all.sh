#!/usr/bin/env bash
set -euo pipefail

echo "==> [1/3] Checking Agenda normative specifications & JSON Schema fixtures..."
uv sync --frozen
uv run python scripts/check_specs.py
uv run ruff check .
uv run ruff format --check .
uv run pyright

echo "==> [2/3] Verifying Go core, encrypted SQLite store, WASI plugin host, Q1 migration, TUI, and Gio GUI..."
go mod tidy
go test -race ./...
go build ./cmd/agenda ./cmd/agenda-tui ./cmd/agenda-gui
rm -f agenda agenda-tui agenda-gui

echo "==> [3/3] Verifying React + Vite + Park UI + Valibot Web client..."
(
  cd web
  npm install
  npm test
  npm run build
)

echo "PASS: All specification, Go, WASI plugin, TUI, Gio GUI, and Web verification gates succeeded."
