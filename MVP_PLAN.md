**Code Laser MVP plan — 2026-09-19**

Build a CLI that turns a source location into a trustworthy, bounded navigation report for Go, Java, C#, JavaScript, TypeScript, and Python. An LLM should be able to identify the target, follow relevant calls, inspect evidence, and recognize missing information without spending its context window on repetition.

This is a proposed implementation plan, not a claim that the backends or performance targets have passed validation.

**Scope and assumptions**

- Required in all six languages: enclosing function/method, incoming and outgoing static call relationships, exact source locations, bounded source excerpts, and explicit analysis limitations.
- Confirmed priority: reliable caller/callee navigation across all six languages comes first. Read/write analysis stays opt-in and support varies by language. Keep the existing Go/Java heuristic available with a clear label; other languages report `unsupported` until individually implemented and tested. Uniform read/write analysis is not a release requirement.
- Analyze saved files in local projects. Begin with macOS and Linux, matching the current Unix-specific workspace locking. Native Windows support needs a separate portability gate.
- Keep the CLI and existing aliases. No hosted service, embeddings, generated code summaries, IDE extension, or whole-program dataflow engine. Existing Rust support can remain, but is outside the six-language certification matrix.

**Current gaps that drive the work**

- `detect.go` lacks C#/Python and several JS/TS extensions. `lsp.go` supplies launch arguments only for Java, omitting the TypeScript server's required `--stdio`.
- Initialization discards server capabilities; readiness handling is Java-specific. The Java integration test can skip when call hierarchy fails.
- `render.go` reduces relative paths to basenames, making different files ambiguous. Compact output repeats symbol records, while JSON repeats both endpoints on every edge.
- `engine.go` keeps only the first callsite, traverses downstream before upstream with a shared budget, and can emit edges beyond the node limit.
- Global `high`/`complete=true` mixes backend results and heuristic analysis. Suppressed empty sections conflate empty, unrequested, and unavailable results.
- There is no verbosity or serialized-size budget. README defaults disagree with the CLI's direction defaults.

**Backend choices**

Use five backend adapters for six languages. Pin an exact server/runtime version in the integration-test matrix before claiming support; an advertised capability alone is insufficient.

| Language | Planned backend | Project and compatibility gate |
| --- | --- | --- |
| Go | `gopls` | `go.mod`, `go.work`, cross-package calls, build configuration. Its call hierarchy describes static calls. [Documentation](https://go.dev/gopls/features/navigation#call-hierarchy) |
| Java | Eclipse JDT LS | Maven and Gradle, including multi-module projects; isolated workspace data and indexing readiness. The current server requires Java 21 or newer. [Project documentation](https://github.com/eclipse-jdtls/eclipse.jdt.ls) |
| C# | `csharp-ls` | `.csproj`, `.sln`, `.slnx`, project references. Require at least 0.27.0 for implemented outgoing calls; certify a specific release. Current setup requires .NET 10 SDK. [Changelog](https://github.com/razzmatazz/csharp-language-server/blob/main/CHANGELOG.md), [setup](https://github.com/razzmatazz/csharp-language-server) |
| JavaScript | `typescript-language-server --stdio` | `.js`, `.jsx`, `.mjs`, `.cjs`; configured and inferred projects, ESM/CommonJS. Pin compatible TypeScript and server versions. [Project documentation](https://github.com/typescript-language-server/typescript-language-server) |
| TypeScript | Same adapter as JavaScript | `.ts`, `.tsx`, `.mts`, `.cts`; `tsconfig.json`, project references, correct JSX language IDs. [Call hierarchy implementation](https://github.com/typescript-language-server/typescript-language-server/blob/master/src/lsp-server.ts) |
| Python | `pyright-langserver --stdio` | `.py`, packages, configured interpreter/import paths, `pyproject.toml`/`pyrightconfig.json`. [Executable](https://github.com/microsoft/pyright/blob/main/packages/pyright/package.json), [call hierarchy implementation](https://github.com/microsoft/pyright/blob/main/packages/pyright-internal/src/languageService/callHierarchyProvider.ts), [configuration](https://github.com/microsoft/pyright/blob/main/docs/configuration.md) |

Do not equate static relationships with runtime coverage. Each adapter owns its known limitations, startup/configuration, readiness, and capability checks; traversal and rendering remain shared. Support a `--root` override when project discovery is ambiguous.

**Output contract**

Every format uses one versioned report model. Include `schema_version`, input, resolved target, backend/version, effective scope, per-section states, symbol records, edges, source excerpts, and output-budget information. Use report-local symbol IDs; each edge references IDs and retains distinct callsite ranges. Repository paths stay relative and unambiguous. External symbols retain package/module identity and a source URI when available; unavailable source locations are explicit. Public positions use one-based lines and Unicode scalar-value columns; adapters convert the negotiated LSP encoding, including UTF-16 surrogate pairs.

The minimum report always preserves target identity and location, requested directions/depth/filters, evidence origin, section states, relevant limitations, and any omission reason. If the target cannot be resolved, emit a structured failure with the input and cause. Never substitute a callee found on the selected line for its enclosing function without making target resolution explicit.

| Section state | Meaning |
| --- | --- |
| `ok` | Requested work finished within the declared scope; zero records means the backend returned none in that scope. |
| `partial` | Some requested work was not completed; preserve available results and the reason. |
| `unsupported` | This backend/analysis cannot provide the requested section. |
| `failed` | Requested work failed without a usable result for this section. |
| `not_requested` | The analysis was disabled. |

Keep analysis state separate from presentation omissions. Reaching the requested depth records an unexplored boundary; it does not imply the rest of the graph is empty. A timeout/node/edge cap makes affected analysis partial. An output byte cap marks presentation truncated even if analysis succeeded. Intentional omissions from verbosity/source settings are recorded separately from budget truncation; every format exposes collected versus displayed callsite counts. Omitted counts are exact only for records already collected; unexplored counts are `unknown`.

Replace global confidence/completeness claims with evidence such as `lsp` and `lexical_heuristic`, plus the scoped states above. Mandatory uncertainty survives every verbosity level and `--no-limitations`; that legacy option may suppress boilerplate only. Source-only fallback must never masquerade as successful call analysis.

**Tunable detail, scope, and size**

| Option | Proposed default | Contract |
| --- | --- | --- |
| `--format compact\|markdown\|json` | `compact` | Serialization only; JSON uses the same normalized symbols/edges. |
| `--verbosity brief\|normal\|full` | `normal` | Amount of evidence displayed; never changes graph depth, direction, or enables variable analysis. |
| `--direction both\|upstream\|downstream\|none` | `both` | Explicit graph scope; preserve `--both`, `--upstream`, and `--downstream` aliases. `none` allows target/source/variable-only reports. |
| `--depth N` | `2` | Maximum call hops from the target. |
| `--max-nodes N`, `--max-edges N` | `100`, `200` | Hard collection limits, including the target and any displayed external boundary symbols. |
| `--max-bytes N` | `16000` | Hard UTF-8 size cap for the entire serialized report, including metadata and trailing newline. |
| `--source none\|target\|neighbors` | By verbosity | `neighbors` includes target and selected callsite excerpts; no recursive source dumping. |
| `--max-source-lines N` | `60` | Total excerpt line cap across the report, still subject to the byte cap. |
| `--reads`, `--writes`, `--variables` | Off | Explicit analyses with per-language availability/evidence labels. |
| `--include-external` | Off | Expand external calls when supported. By default, show known external calls as labeled boundary leaves without traversing their dependencies. |
| `--timeout D` | `60s` | End-to-end deadline, including startup, indexing, retries, and traversal; existing phase limits remain subordinate. |
| `--root PATH` | Detected | Override the analysis workspace root. |
| `--debug` | Off | Operational logs on stderr, independent of report detail. |

Explicit source options override verbosity presets. Invalid/contradictory options fail clearly. Raising verbosity never raises collection or byte limits implicitly. The default format/direction and external-boundary behavior are deliberate pre-1.0 changes: document them and preserve existing flag aliases.

| Verbosity | Included detail |
| --- | --- |
| `brief` | Minimum report, concise symbol table, edges with one representative callsite and total collected callsite count; no source by default. |
| `normal` | Brief plus available qualified signatures and bounded target source. Include the selected line, declaration, and explicit markers for excerpt gaps. |
| `full` | Normal plus all collected callsite locations and selected neighboring callsite excerpts, within the same limits. |

“Full” means all available detail permitted by the requested scope and budgets. A report can still be partial or truncated.

**Context-window efficiency**

- Store/render each symbol once; deduplicate edges by identity, never by shortened display text. Preserve distinct overloads, same-named files, and multiple callsites.
- Traverse breadth-first, balancing incoming and outgoing work at each depth. Prefer direct relationships before deeper ones and repository-local relationships before external boundary leaves at the same depth; include test callers and label them where reliably identifiable.
- Reserve space for the minimum report and omission summary first, then direct relationships from both directions, then a bounded target excerpt, deeper relationships, and optional detail. A high-fanout target may exhaust the budget; state which directions/details were omitted.
- Trim whole records/excerpt lines and retain referenced symbols. Never slice rendered text or emit dangling IDs/invalid JSON. Reject a budget too small for the minimum report with a concise error.
- Keep ordering deterministic for unchanged inputs and the same collected results. Omit timestamps, absolute paths, and routine runtime logs from default compact output.
- Read source excerpts from the analyzed file version. If a relevant file changes during collection, mark affected evidence stale/partial and request a rerun rather than combining mismatched source and relationships.
- Byte limits are exact; token estimates are not model-independent. Defer an exact `--max-tokens` feature until an explicit tokenizer contract exists. Measure actual tokens with a named, pinned tokenizer during evaluation.
- Give omitted/unexpanded symbols queryable locations where known. An agent can rerun on those locations or raise a limit; cursors and pagination can wait.

Illustrative brief output (`VERSION` stands for the certified backend version; IDs are local, and `UP`/`DOWN` label direction relative to `s0`):

```text
REPORT schema=1 input=internal/checkout/service.go:57
TARGET s0 Checkout.Place(Order) error @ internal/checkout/service.go:40-68
SCOPE both depth=2 external=boundary
EVIDENCE calls=lsp backend=gopls@VERSION LIMIT static_calls_only
STATE upstream=ok downstream=partial(reason=timeout) reads=not_requested writes=not_requested
SYMBOL s1 api.CreateOrder @ internal/api/orders.go:20-37
SYMBOL s2 Store.Save(Order) error @ internal/store/orders.go:80-98
UP s1 -> s0 @ internal/api/orders.go:31 sites_shown=1 sites_collected=1
DOWN s0 -> s2 @ internal/checkout/service.go:57 sites_shown=1 sites_collected=1
OUTPUT verbosity=brief source=none truncated=false nodes=3 edges=2 max_bytes=16000
UNEXPLORED downstream=unknown resume=internal/store/orders.go:80
```

**Implementation order and verification**

1. **Freeze the contract and prove backend feasibility.** Update proposed defaults/schema and create tiny cross-file fixtures for all six languages. First exercise C# outgoing calls and Python incoming/outgoing calls to retire the largest integration uncertainty. Pin server/runtime versions. Verify both directions against fixture ground truth; document unsupported dynamic cases.

2. **Harden target resolution and execution.** Work in `detect.go`, `lsp.go`, `engine.go`, and `types.go`: enclosing-symbol-first resolution, language-aware project roots, launch arguments, capability handling, server configuration requests, readiness, position conversion, total deadlines, cancellation, partial results, and cleanup. Avoid broad refactoring; introduce only the small adapter boundary required by actual differences. Verify body-line/blank-line resolution, overloads, Unicode, project-load failure, timeout, and process cleanup.

3. **Certify all six languages.** Add C#/Python and missing JS/TS extensions; validate existing Go/Java and JS/TS independently. Each adapter must pass headless startup, cross-file callers/callees, repeated callsites, recursion, project boundaries, and known-limitation fixtures. Missing capability or an unexpected empty hierarchy fails the release job; fallback cannot pass this gate.

4. **Implement bounded LLM output.** Work in `cli.go`, `types.go`, `engine.go`, and `render.go`: normalized identities, balanced traversal, collection limits, detail presets, excerpts, byte budgeting, and all three serializers. Verify duplicate basenames, high fanout, graph diamonds/cycles, budget exhaustion, section states, deterministic ordering, and valid references/JSON across every verbosity/format combination.

5. **Validate usability and ship the contract.** Update README, help, installation/version matrix, examples, and `CLAUDE.md` together. Publish the schema and exit-code behavior: `0` when requested analyses finish within scope, `1` for analysis failure/partial/unsupported requested work, `2` for invalid input/options. A partial report remains available on stdout; display-only truncation is reported in the document and does not change exit status. JSON-mode operational failures remain structured. Keep stdout report-only and diagnostics on stderr. Run the release gates below before calling the six-language MVP complete.

**Release gates**

- Run `go test ./...` and `go test -race ./...`; run pinned, non-skipping backend integration jobs for all six languages on supported platforms. The same report-contract checks apply to every language.
- All declared static fixture relationships and callsites match ground truth. Explicit fixtures cover unsupported/dynamic behavior, missing backends, unresolved imports, ambiguous roots, indexing failure, nested functions, overloaded methods, and empty results.
- Every accepted byte budget is respected; every rendered edge resolves to an emitted symbol; all snippets have locations and gap markers. No verbosity hides a failure, heuristic origin, active filter, or truncation.
- Proposed latency targets: cold p95 at most 60 seconds and repeated-query p95 at most 10 seconds on fixed, representative projects. Require 30/30 successful, expected results per case; timeouts, failures, and unexpected partial/fallback reports fail the gate. Record hardware, source size, dependency state, cache state, and all measurements. These are targets, not measured results. If repeated queries miss the target, profile startup/indexing first; introduce project-session reuse only if needed, with file-change freshness and shutdown tests.
- Evaluate at least 30 navigation/edit-preparation tasks, five per language, using one fixed LLM configuration. Score correct target identification, callers/callees, uncertainty interpretation, and next-file selection against source-based answers. Require at least 90% correct answers and no accuracy regression from the unbudgeted report; record input tokens, tool calls, and elapsed time against a search/read baseline.
- On repeated-symbol fixtures, target at least 30% fewer tokens than the current repeated-endpoint representation at equal evidence coverage. Do not count dropped facts as compression. Freeze the tokenizer/version and evaluation fixtures; tune defaults from these results.
