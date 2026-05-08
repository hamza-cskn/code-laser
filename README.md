# code-laser

`code-laser` provides a compact call/dependency slice for a precise source line.

## MVP (v0.1)

- Go support via `gopls`
- Java support via `jdtls` (basic LSP call hierarchy path)
- `file:line` input
- Enclosing symbol detection
- Upstream callers and downstream calls
- Recursive depth with cycle protection
- Node cap truncation (`--max-nodes`)
- Markdown and JSON output

## Usage

```bash
code-laser <file>:<line>
code-laser <file>:<line> --downstream
code-laser <file>:<line> --upstream
code-laser <file>:<line> --both
code-laser <file>:<line> --depth 3
code-laser <file>:<line> --json
code-laser <file>:<line> --out report.md
code-laser <file>:<line> --reads
code-laser <file>:<line> --writes
code-laser <file>:<line> --variables
```

Default behavior is `--both --depth 2 --format markdown --max-nodes 100`.

Variable analysis is heuristic and currently scans the target function for local,
parameter, and field reads/writes in Go and Java source.

## Build

```bash
go build -o code-laser ./cmd/code-laser
```

If your environment blocks default Go cache paths, use:

```bash
GOCACHE=$(pwd)/.gocache go build ./...
```
