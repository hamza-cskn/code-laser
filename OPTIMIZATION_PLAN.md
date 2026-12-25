# Code Laser optimization and release plan

Date: 2026-09-23. Status: implementation in progress, not a release certification.

Implemented and verified in the first optimization pass: source-bound callsite validation with explicit partial evidence, exact node-versus-edge diagnostics, inherited Java dependency caches with isolated JDT workspace/configuration, and single-read callsite conversion. Repeated backend relationships remain separate graph records; only consecutive identical Markdown and compact output lines are counted and collapsed at rendering. The private ArenaCore smoke took 4.6 seconds on the existing machine state and displayed the repeated `bindSingleton` line as `32x`, with no impossible source locations. Shared-budget direction fairness, clean-install management, and the expanded pinned backend gate remain release blockers.

This plan supersedes the implementation ordering and readiness claims in MVP_PLAN.md. Its navigation/output principles remain useful, but its current-gap inventory is historical. Small six-language fixtures have passed locally; the real-project smoke test exposed correctness and usability gaps that block release.

## 1. Evidence and scope

| Observation | What it establishes | What remains unknown |
| --- | --- | --- |
| ArenaCore default run failed after about 60 seconds while importing Gradle | Default deadline was exhausted before navigation | Which import activities dominated the delay |
| Extended run succeeded in 210 seconds | Import eventually completes | This was after a failed attempt, not a pristine cold-start measurement |
| Subsequent invocation succeeded in about 11 seconds | Persisted state materially improves this case | Repeated-run distribution and proportion spent restarting/indexing |
| Correct target was Builder.build(), lines 259–357 | Target selection worked for this location | Nested lambdas, overloads and other body locations need coverage |
| Same bindSingleton relationship appeared 32 times, each carrying 32 sites | Duplicate relationships waste collection and output budgets | Whether backend records differ in opaque data and how sites overlap |
| Output attributes calls to IEventBus.java:270; that file has 48 lines | At least some reported evidence is invalid | Backend defect versus client misinterpretation or reused hierarchy data |
| Ten-edge run emitted four symbols and no upstream edges | Hard edge cap held, but duplicates and direction order starved callers | Fair allocation across directions |
| Ten-edge run said “max nodes reached: 10” | Limit reason is incorrect | Other diagnostic/state mismatches |
| Normal Markdown dropped the whole target excerpt at 16 KB | Presentation priority is poor | Bytes recoverable without dropping distinct evidence |

Scope: improve the existing CLI and five backends for six languages. Read/write analysis stays optional and explicitly heuristic. No architectural rewrite, new language, hosted service, or expanded analysis feature. Initially validate macOS and Linux; Windows requires separate locking/path/process work.

Private real-project smoke tests remain manual and git-ignored. Do not copy ArenaCore source, absolute paths, protocol dumps, or private build configuration into tracked fixtures. Use small independently written fixtures for portable regressions.

## 2. Execution order

| Stage | Priority | Deliverable | Dependency |
| --- | --- | --- | --- |
| A | P0 | Trustworthy target and callsite evidence | None |
| B | P0 | Fair traversal, accurate limits, counted repeated output lines | A |
| C | P0 | Profiled Java import and safe cache reuse | Baseline instrumentation; can be investigated alongside A/B |
| D | P1 | Useful bounded output with efficient source access | A/B |
| E | P1 | Reproducible installation and environment diagnostics | Version/runtime decisions from C |
| F | Release gate | Clean-environment and representative-project validation | A–E |
| G | Deferred | Session reuse and broad LLM benchmarking | F, plus evidence that further work is necessary |

Ship each stage as a focused, reviewable change. Do not mix broad refactoring into bug fixes. Do not declare readiness solely because a command exits zero or the tiny backend matrix passes.

## 3. Stage A — evidence correctness

Primary files: internal/laser/engine.go, lsp.go, types.go, source.go.

1. Trace the invalid IEventBus location from raw outgoing-call response through conversion to rendering. Retain each request item, response URI/ranges, selection range and opaque backend data in a local debug artifact. Compare depth one with depth two and directly query the suspect declaration.
2. Establish canonical symbol identity from normalized URI and declaration selection range; preserve backend-specific opaque data only for protocol requests. Do not identify overloads by display names or truncate signatures to establish identity.
3. Verify target identity against the enclosing declaration in the requested file. Accommodate servers whose hierarchy range covers only the name while document symbols cover the body. Preserve the verified body range for target excerpts. Audit the Java lexical fallback: heuristic parsing alone must not silently earn verified semantic status.
4. Verify callsite ownership and range semantics. Outgoing ranges belong to the caller; incoming ranges belong to the incoming caller. Validate file existence, line/column bounds and source version when available. Valid bounds alone do not prove semantic correctness; representative fixtures need exact source assertions.
5. If a backend supplies invalid or ambiguous evidence, do not invent a file, clamp the line, or mark the section fully successful. Keep independently valid relationships, omit invalid sites with a reason, and mark the affected section partial. Keep unavailable source distinct from invalid source.
6. Preserve structured unresolved/failure output in JSON mode, including input, backend and reason. No successful-looking empty target record.

Acceptance: no impossible ArenaCore locations; every retained suspect relationship is source-checked or explicitly qualified. Portable fixtures cover nested declarations, overloads, interface calls, same-name symbols, encoded paths, non-BMP Unicode and selection-only hierarchy ranges. Existing wrong-function protection remains intact.

## 4. Stage B — graph normalization and limits

Primary files: internal/laser/engine.go, types.go, output.go.

1. Preserve every backend relationship and callsite in the graph. Collapse only consecutive identical rendered Markdown and compact edge lines, displaying the exact repetition count (`32x`). JSON retains each record. Keep output order deterministic.
2. Count admitted graph records toward the edge cap, unique admitted symbols toward the node cap, and the target as one node. Keep collection, display, and omission counts distinct.
3. Separate global symbol admission from expansion state. Track expansion by direction and symbol, with depth where needed: a node visited downstream must not suppress its upstream exploration. Cover cycles, diamonds and a symbol reachable in both directions.
4. Schedule breadth-first across both directions at each depth. Alternate available incoming/outgoing work deterministically, prioritize direct edges before deeper work, and let an idle direction yield capacity. Keep one total budget; do not give each direction an independent cap.
5. Replace the hitMax boolean with explicit stop reasons: nodes, edges, deadline, request error, invalid evidence. Emit one accurate warning per relevant limit. Mark unattempted work as partial with the reason it was not attempted.
6. Reconcile external-call behavior across implementation, help and plan. The existing plan describes boundary leaves while current traversal filters external edges. Document and test one explicit policy before tuning budgets; avoid silently changing scope during optimization.

Acceptance: ArenaCore displays repeated build→bindSingleton lines once with the correct `Nx` count while JSON retains the original records. The ten-edge case gives both directions an opportunity. No output exceeds either shared cap. Edge exhaustion never claims node exhaustion. Unknown unexplored counts remain unknown.

## 5. Stage C — Java startup, cache policy and deadlines

Primary files: internal/laser/lsp.go, workspace.go, engine.go, debug.go, cli.go.

### Measure before changing defaults

Record backend/runtime versions, dependency state, workspace state, phase durations, request counts and errors. Distinguish:

- Dependency-cold: runtime and backend installed, project dependency caches absent.
- Workspace-cold: dependencies cached, fresh JDT workspace.
- Workspace-warm: repeat CLI invocation using persisted workspace and dependencies.
- Live-session: only if a later session implementation exists.

Measure executable resolution, lock wait, spawn/init, project import, document readiness, target preparation, each direction, source reads, rendering and cleanup separately. Confirm effective Gradle home and JVM from the actual subprocess, not just shell variables. Inspect Gradle download/import logs; do not attribute all cold time to HOME isolation without measurement.

### Preserve isolation where necessary, reuse dependencies where safe

1. Keep Eclipse workspace/configuration isolated per canonical project and backend version. Inspect root-key collisions, alternate workspace selection and whether environment/configuration paths select the same workspace instance.
2. Preserve caller-provided Gradle/Maven settings, credentials, proxy configuration and explicit cache overrides. Stop unintentionally redirecting dependency discovery with a blanket temporary home. Select the smallest targeted configuration change supported by JDT/Gradle; verify it experimentally.
3. Reuse the normal dependency cache by default where safe, while retaining a documented isolation option only if a concrete use case requires it. Never log credentials or copy entire user configuration directories into reports.
4. Make cache ownership/lifecycle explicit: persistent workspace location, version invalidation, stale-lock handling, safe eviction, and recovery after interrupted imports. Do not delete user dependency caches. Canonicalize project paths and use collision-resistant workspace keys.
5. Check Java required by the project separately from Java running JDT. Report Gradle-wrapper/JVM incompatibility, absent toolchains, dependency-resolution failures and authentication errors distinctly.
6. Base readiness on verified backend events/request behavior. Correlate progress tokens; an unrelated “Building end” or a cached notification must not satisfy readiness. A backend advertising support is not proof the project loaded successfully. Surface project-load failures even when a symbol query returns empty.

### Bound the whole operation honestly

Keep one parent deadline through executable probing, workspace locking, retry delays, startup, import, requests, source work and shutdown. Subordinate phase deadlines cannot restart the budget. Ensure timeout kills/reaps the backend and does not leave locks or subprocesses behind; document any bounded teardown tolerance.

Emit concise phase/progress diagnostics on stderr during long imports, with report-only stdout. Timeout errors should identify the phase and provide a useful retry action. A longer explicit --timeout can help first import; raising the default must be a measured product decision, not a substitute for cache fixes. Consider an explicit preparation command only if cache fixes and documentation cannot provide a clear cold-start workflow.

Acceptance: compare fresh workspace with shared dependencies against the recorded baseline; show where time was saved. Warm ArenaCore default runs finish without fallback or timeout. Missing dependencies/toolchains fail with actionable diagnostics. Cancellation during import releases resources. A cold network download remains visible and bounded rather than being promised a universal 60-second success.

## 6. Stage D — useful output and local work efficiency

Primary files: internal/laser/output.go, source.go, engine.go, types.go.

1. Count consecutive identical edge lines at the Markdown and compact output sinks without changing graph records. Separate collected records/sites from shown lines and omitted records. Markdown must distinguish one displayed site from 32 collected sites.
2. Reserve the mandatory envelope and omission summary first. Prefer direct relationships from both directions and a minimal declaration/query excerpt over deeper relationships and optional read/write detail. Preserve explicitly requested source where the budget permits; otherwise record the explicit omission.
3. Trim source by whole lines/ranges, then lower-priority records; do not drop every excerpt immediately. Include gap markers and correct source line numbers. Budget every optional field/section, including verbose backend metadata and repeated diagnostics; identify the true minimal envelope.
4. Normalize backend version metadata to a concise version. gopls currently returns a JSON build-info string containing dependencies; keep raw details in debug logs, not the routine report envelope.
5. Cache file reads and UTF-16-to-scalar conversion data within one invocation. Repeated callsites in one file should not reread the entire file. Track source version/mtime so cached text does not combine stale content with fresh locations.
6. Profile the repeated-render trimming loop. If material, select record groups or use a bounded search to reduce full serializations, followed by one exact final byte check. Include the CLI’s trailing newline in that check. Never trade valid JSON or accurate counts for approximate byte sizing.

Acceptance: normal ArenaCore text output shows counted repeated lines, valid evidence, useful target context and accurate omissions within 16 KB. All three formats honor explicit source and full callsite settings. Identical collected evidence produces deterministic output. Compression measurements compare equal evidence coverage, not fewer facts.

## 7. Stage E — clean installation and dependency management

Primary files: README.md, cli.go, lsp.go; small new manifest/setup/CI files as needed.

1. Add a single checked-in backend/runtime manifest. Record exact backend versions, compatible runtime versions, OS/architecture support, artifact URLs/checksums or package-lock references. Use it for bootstrap, integration assertions and documentation. Eliminate divergent @latest install advice.
2. Initial observed backend baseline: gopls 0.21.0; JDT LS distribution 1.61.0 (reports 1.61.0-SNAPSHOT); csharp-ls 0.27.0 (reports 0.27.0.0); TypeScript language server 6.0.0; Pyright 1.1.411. The successful run also used globally installed TypeScript 6.0.2 while fixture manifests name 5.9.2: capture the TypeScript actually loaded and standardize it before calling the matrix fully reproducible.
3. Enforce exact version identity, not substring matches. Verify the executable actually launched. A neighboring pyright command does not prove pyright-langserver belongs to the same installation. Pin JDT artifact/build identity and runtime separately.
4. Choose one supported installation route per platform and document it. Prefer project-independent user tool storage, optional per-language installs, idempotent setup, verified downloads and explicit PATH/runtime configuration. Do not depend on temporary /tmp installations surviving reboot or upgrade unrelated system packages.
5. Add a small doctor command: locate actual backend/runtime, check compatibility, project root, cache writability, wrapper/toolchain presence and dependency readiness. Report exact remedy and distinguish required failures from optional analyses. It must not install software or execute arbitrary project builds silently.
6. Provide build/install/uninstall and upgrade instructions; publish versioned binaries with checksums if distribution is in scope for release. Uninstall removes only tool-owned artifacts, never shared Gradle/Maven/NuGet caches. Keep backend upgrades explicit and recertified.
7. Build certification in isolated disposable fixture copies, restoring required dependencies with pinned tools. Pin Maven plugins, .NET SDK, Node/TypeScript and Go toolchain as needed. Keep generated .project/.classpath/.settings, bin/obj and build outputs out of tracked fixtures.

Acceptance: on a fresh supported runner, follow the documented install path and run every language without hand-written environment patches. A second setup run is safe and fast. Missing backend, wrong version, unwritable cache and unavailable network produce actionable errors. No dependency is implicitly sourced from a developer’s temporary tool directory.

## 8. Validation and measurement

### Portable regression and integration checks

Use deterministic in-process or controlled-backend fixtures for duplicate edges/sites, invalid attribution, target mismatch, fair direction scheduling, cycle/diamond expansion, limits, end-to-end cancellation and output budgeting. Do not encode the private ArenaCore project in automated tests.

Expand the pinned six-language gate beyond nonempty/contains assertions: exact expected target, edge set, file/range and site set, with no unexplained extras. Include repeated calls, interface dispatch, overloads, nested symbols, multi-file and representative multi-module imports. Explicitly distinguish language limitations from client bugs. Missing servers and failed project loads fail certification.

Run unit tests, race tests, vet, build and diff checks after relevant changes. Run the backend gate on clean macOS and Linux runners. Add clean-install validation; a warm local run is a separate result.

### Manual ArenaCore checks — ignored, never automated

Create a dedicated ignored local smoke directory for commands, environment/version inventory, elapsed times, exit statuses, rendered reports and protocol logs. Verify git check-ignore before writing artifacts. Keep private paths out of tracked plan examples. Do not add a CI job or automated runner for this project.

Manually repeat the original location under default Markdown, depth-one full JSON, bounded ten-edge JSON, target-only source and both directions. Inspect the formerly duplicated relationship and invalid interface callsites against source. Verify small budgets do not erase all callers merely because downstream ran first. Record JDT/Gradle-generated external-project changes and restore only confirmed tool-generated artifacts when safe.

Do not destroy normal caches to simulate cold starts. Use disposable tool-owned workspace/cache directories for measurements and label whether dependencies are shared. Compare cached and isolated dependency configurations with identical source and runtime versions.

### Performance scorecard

Record elapsed/phase time, peak memory where measurable, backend request count, files/bytes read, raw versus unique edges/sites, output bytes, retained evidence, exit status and partial/fallback reasons. Report first-run and warmed results separately.

Treat workspace-cold <=60 seconds and warm p95 <=10 seconds as provisional objectives on named representative projects/hardware, not established guarantees. Establish baseline distributions first. For release performance claims collect at least 30 runs per stated case and report p50/p95 plus all failures; private-project repetitions stay manual. Dependency-cold performance is network-dependent and requires a separately stated preparation experience and upper bound.

No “speedup” may come from dropping distinct edges/sites, shortening scope, hiding failed imports or relabeling partial work as complete.

## 9. Deferred optimizations and release decision

After correctness, cache reuse and clean-install gates pass, profile warm costs. Introduce live session reuse only if repeated initialization still dominates and misses the agreed target. Before enabling it, specify project/backend/configuration identity, source/build-file invalidation, file watching, concurrent clients, idle eviction, memory bounds and shutdown behavior. Do not cache analysis results across source changes without a freshness contract.

Likewise defer broad LLM benchmarking, embeddings, new analysis features, and aggressive parallel backend requests. First establish equal-evidence output savings and bounded resource behavior. Any later concurrency work needs backend-specific safety evidence.

Release requires all of the following:

- No known wrong-target or impossible callsite reports; failures and uncertainty are explicit.
- Counted repeated text lines, preserved graph records, fair bounded traversal and correct limit/omission diagnostics.
- Successful representative manual smoke results, not merely passing tiny fixtures.
- Measured startup behavior with documented dependency-cold preparation and safe cache reuse.
- Exact backend/runtime provenance and reproducible clean installation on each claimed platform.
- Unit/race/static/build checks and expanded pinned integration checks pass.

Until these gates pass, describe the project as an MVP candidate with locally demonstrated backend feasibility. Prior “MVP-ready” statements were broader than the evidence supported.
