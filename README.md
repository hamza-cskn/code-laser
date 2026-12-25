# code-laser

`code-laser` turns a precise source location into a bounded static call-navigation report for an LLM or a developer.

The MVP targets Go, Java, C#, JavaScript, TypeScript, and Python. It uses each language's semantic language server and labels incomplete, unsupported, and failed analyses explicitly. Dynamic calls, reflection, runtime configuration, and some interface dispatch cannot be proven by a static call hierarchy.

## Usage

```bash
code-laser <file>:<line>
code-laser internal/service.go:42 --verbosity brief --max-bytes 8000
code-laser src/App.java:18 --direction upstream --depth 3
code-laser app.py:12 --source neighbors --format markdown
code-laser app.py:12 --format stacktrace
code-laser Program.cs:20 --json --out report.json
code-laser handler.ts:30 --variables
```

The default is `--direction both --depth 2 --format compact --verbosity normal --max-nodes 100 --max-edges 200 --max-bytes 16000`.

## Codex and Claude Code plugin

This repository contains a shared `analyze` skill for both agents. Build the CLI, make `code-laser` available on `PATH`, then install the local plugin:

```bash
go build -o code-laser ./cmd/code-laser
ln -s "$(pwd)/code-laser" "$HOME/.local/bin/code-laser"  # if the link does not already exist
codex plugin marketplace add "$(pwd)"
codex plugin add code-laser@code-laser-local
claude plugin marketplace add "$(pwd)"
claude plugin install code-laser@code-laser-local --scope user
```

Start a new agent session to load the skill. In Claude Code, invoke `/code-laser:analyze <file>:<line>`; in Codex, request Code Laser analysis of a source location. The language server for the target language must also be installed (see below). The local `PATH` link points to this checkout's binary, so rebuild after source changes and recreate the link if you move the checkout.

Analysis scope, report detail, and serialization are independent:

- `--direction both|upstream|downstream|none`, `--depth`, `--max-nodes`, and `--max-edges` control analysis.
- `--verbosity brief|normal|full` controls displayed evidence.
- `--source auto|none|target|neighbors` and `--max-source-lines` control source excerpts.
- `--format compact|markdown|json|stacktrace` controls serialization.
- `--max-bytes` is a hard UTF-8 output limit. Whole records are removed before serialization; JSON remains valid.

`--reads`, `--writes`, and `--variables` are optional lexical analyses. They are currently implemented for Go and Java and are labeled `lexical_heuristic`. Other languages return `unsupported` for those requested sections without weakening caller/callee results.

Every requested section has one state: `ok`, `partial`, `unsupported`, `failed`, or `not_requested`. An empty `ok` section means the backend returned no relationships inside the requested scope. It does not claim that no runtime relationship can exist.

## Language servers

Install the backend needed for the input language and put its executable on `PATH`.

| Language | Executable | Certified MVP version | Important requirement |
| --- | --- | --- | --- |
| Go | `gopls` | 0.21.0 | A loadable Go module/workspace |
| Java | `jdtls` | 1.61.0 | Java 21 or newer; Maven and Gradle projects supported by JDT LS |
| C# | `csharp-ls` | 0.27.0 | .NET 10 SDK |
| JavaScript/TypeScript | `typescript-language-server` | 6.0.0 | Compatible TypeScript installation; launched with `--stdio` |
| Python | `pyright-langserver` | 1.1.411 | Project imports/interpreter configured for Pyright; launched with `--stdio` |

Use `--root PATH` when automatic project-root discovery is ambiguous. JavaScript extensions `.js`, `.jsx`, `.mjs`, and `.cjs`; TypeScript extensions `.ts`, `.tsx`, `.mts`, and `.cts`; Python `.py`/`.pyi`; and C# `.cs` are recognized.

## Output semantics

The report schema is versioned. Symbol IDs such as `s0` are local to one report and may refer to different declarations in another report. Symbol identity retains the backend declaration selection, including columns, so same-named declarations on the same line remain distinct. Names and signatures are display labels, not cross-report IDs.

Every format includes the project root. Relative file paths resolve from that root and retain module and `src/main`/`src/test` boundaries; absolute paths remain absolute. Non-file backend URIs are not local filesystem paths. Source positions use one-based lines and Unicode scalar columns, with exclusive position-range ends. Columns are omitted when source positions cannot be converted. Excerpt line ranges are inclusive.

Arrows mean static caller-to-callee relationships reported by the backend. They do not establish execution order, invocation frequency, guaranteed execution, or complete side effects. `evidence=lsp` names the provenance; relationships are not independently source-verified. Java lambda creation does not itself execute the body, and a supplier may be invoked immediately or later by the receiving implementation. Inspect bodies, tests, configuration, or runtime evidence to answer those questions.

`stacktrace` shows an indented static call tree rooted at the selected function. Upstream frames show callers at their callsites; downstream frames show callees at their declarations. `via` names the parent frame. Each returned edge appears once (consecutive identical frames may be counted with `Nx`); repeated symbols expand their children once, and cycles stop expansion. This is not a runtime stack trace.

Callsite evidence is explicit in compact, Markdown, and JSON:

- `sites_shown` / `call_sites_shown`: entries actually displayed; brief and normal show the first retained entry, full shows all retained entries.
- `sites_collected` / `call_sites_collected`: entries retained after range checking, including repetitions. This is neither a unique-location count nor a runtime-call count.
- `sites` / `call_site_evidence.state`: `available`, `partial`, or `unavailable`. Reasons distinguish `backend_empty`, `invalid_ranges`, `source_unreadable`, and `not_collected` when evidence was never recorded.
- `validation=range_bounds_checked` means source line/column bounds were checked; it does not verify the relationship. Rejected and unreadable entries have separate counts.
- `Nx` in text formats counts only consecutive identical rendered lines. It does not merge graph records, combine callsites, or multiply the callsite count. JSON retains every edge record admitted to the report, subject to the output budget.

Source coverage shows the target's declaration line range, displayed ranges, and omitted-line count. Reaching `--max-source-lines` is explicitly marked as display truncation. Byte trimming updates coverage and records per-direction edge omissions; a section whose returned edges were removed is not reported as a backend-empty result. `partial`, `failed`, `unsupported`, and `not_requested` remain distinct, with known failure reasons retained.

Compact output uses labeled records. Markdown is for review. JSON is the machine-readable representation; schema 1 gains additive contract, location, evidence, and omission fields. Operational diagnostics use stderr; report output uses stdout. Exit codes are:

- `0`: requested analyses completed within scope;
- `1`: requested analysis failed, is partial, or is unsupported;
- `2`: invalid input or options.

Display-only byte or source-line truncation is recorded in the report and does not change the exit code. A byte limit too small for the mandatory report metadata returns an explicit error.

## Build and test

```bash
go build -o code-laser ./cmd/code-laser
go test ./...
go test -race ./...
```

If the default Go cache is unavailable:

```bash
GOCACHE=$(pwd)/.gocache go test ./...
```

The backend certification matrix is an explicit integration gate and never skips missing servers:

```bash
go test -tags=integration ./internal/laser -run TestCertifiedBackendMatrix
```

All six language servers and their runtimes must be installed before running that gate. See [MVP_PLAN.md](MVP_PLAN.md) for the acceptance criteria and remaining performance/LLM evaluation work.
