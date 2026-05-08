# code-laser

`code-laser` provides a compact call/dependency slice for a precise source line.


## Example output

`code-laser $REPO_PATH/Finalizers.java:16 --upstream --downstream --read`
```md
# Code Laser Report

## Input

- File: `Finalizers.java`
- Line: `16`

## Project

- Root: `.../Users/hamza/project-zombie/arena-core`
- Language: `java`
- Backend: `jdtls`

## Status

- Mode: `lsp`
- Confidence: `high`
- Complete: `true`

## Target

- Symbol: `defer(Runnable) : void mc.obliviate.arenacore.scope.Finalizers`
- Location: `Finalizers.java:15-23`

## Upstream Callers

- `defer(Runnable) : void Finalizers.java:15`
  - `defer(Runnable) : void LifecycleScope.java:61` (call site: `LifecycleScope.java:62`)
    - `testDeferRunsOnClose() : void LifecycleScopeTest.java:129` (call site: `LifecycleScopeTest.java:132`)
    - `testCloseIsIdempotent() : void LifecycleScopeTest.java:139` (call site: `LifecycleScopeTest.java:142`)
    - `testMultipleListenersAndDefersAllCleanedOnClose() : void LifecycleScopeTest.java:186` (call site: `LifecycleScopeTest.java:195`)
    - `testMultipleDefersAllRunOnClose() : void LifecycleScopeTest.java:269` (call site: `LifecycleScopeTest.java:274`)
    - `testDeferExecutionOrderIsLifo() : void LifecycleScopeTest.java:295` (call site: `LifecycleScopeTest.java:301`)
    - `testDeferWithExceptionDoesNotStopOtherDefers() : void LifecycleScopeTest.java:315` (call site: `LifecycleScopeTest.java:321`)
    - `testMixedOperationsOnSameScope() : void LifecycleScopeTest.java:495` (call site: `LifecycleScopeTest.java:509`)
    - `testManyDefers() : void LifecycleScopeTest.java:591` (call site: `LifecycleScopeTest.java:596`)
    - `testAutoCloseWithException() : void LifecycleScopeTest.java:619` (call site: `LifecycleScopeTest.java:623`)
  - `onUnsubscribe(Runnable) : void EventBus.java:163` (call site: `EventBus.java:164`)
    - `attach(Subscription) : Subscription LifecycleScope.java:43` (call site: `LifecycleScope.java:48`)
    - `Subscription(EventListener<?>, Runnable) EventBus.java:154` (call site: `EventBus.java:156`)

## Downstream Calls

- `defer(Runnable) : void Finalizers.java:15`
  - `isFinalized() : boolean Finalizers.java:11` (call site: `Finalizers.java:22`)

## Reads

- `defer(Runnable) : void`
  - `runnable` `Finalizers.java:16` [local_or_parameter]
  - `this.finalized` `Finalizers.java:17` [field]
  - `runnable` `Finalizers.java:18` [local_or_parameter]
  - `runnable` `Finalizers.java:20` [local_or_parameter]
  - `this.finalizers` `Finalizers.java:20` [field]

## Limitations

- dynamic calls may be incomplete
- interface dispatch may be incomplete
- reflection is not analyzed
- runtime config is not evaluated
```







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
