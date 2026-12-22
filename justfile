# One place for the everyday commands. `just` alone lists them.

set windows-shell := ["powershell.exe", "-NoLogo", "-NoProfile", "-Command"]

# List the commands
default:
    @just --list

# Install the dependencies of both sides
setup:
    go mod download
    uv sync --directory python

# Format everything
fmt:
    golangci-lint fmt ./...
    uv run --directory python ruff check --fix .
    uv run --directory python ruff format .

# Linters and formatting, nothing is changed
lint:
    golangci-lint run ./...
    uv run --directory python ruff check .
    uv run --directory python ruff format --check .

# All tests
test:
    go test ./...
    uv run --directory python pytest -q

# Linters and tests: run it after a change
check: lint test

# Run a Go program from backend/cmd, for example: just go chatradar
go program *args:
    go run ./backend/cmd/{{program}} {{args}}

# Run a Python module, for example: just py chatradar
py module *args:
    uv run --directory python python -m {{module}} {{args}}
