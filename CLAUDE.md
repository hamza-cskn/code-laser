## Mandatory Code-Laser Workflow

Before modifying a non-trivial function, Claude MUST run:

`code-laser <file>:<line> --both --depth 2`

Claude MUST inspect the Code Laser output before editing.

Use Code Laser to identify:
- enclosing function/method
- upstream callers
- downstream calls
- related files
- obvious side effects
- risky dependencies

Code Laser output is navigation intelligence, not absolute truth.
Claude must verify exact source files before applying changes.
