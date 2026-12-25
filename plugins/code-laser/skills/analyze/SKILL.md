---
name: analyze
description: Inspect the enclosing function and its static callers and callees around a source location with the Code Laser CLI. Use for call-graph navigation and impact analysis in Go, Java, C#, JavaScript, TypeScript, or Python.
---

Run `code-laser <file>:<line>` using the user's source location. For a visual call tree, use `--format stacktrace`; for structured processing, use `--format json`. Use `--root <project>` when root detection is ambiguous. Keep `--depth`, `--max-nodes`, `--max-edges`, `--max-bytes`, and `--timeout` bounded; increase them only when the task needs more context.

Read section states, warnings, omissions, callsite evidence, and source coverage before drawing conclusions. The graph is static navigation evidence, not runtime execution order or proof that all calls were found. `Nx` counts consecutive identical output lines; it does not multiply runtime calls. Verify relevant source and tests before editing or asserting behavior.

If `code-laser` is unavailable, report the missing executable. If its language-server backend is unavailable, report the missing server named in the diagnostic instead of inventing graph results.
