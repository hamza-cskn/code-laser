package laser

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const version = "0.1.0"

var errHelp = errors.New("help requested")

func Run(args []string) int {
	cfg, err := parseArgs(args)
	if err != nil {
		if errors.Is(err, errHelp) {
			_, _ = io.WriteString(os.Stdout, helpText())
			return 0
		}
		fmt.Fprintln(os.Stderr, err.Error())
		return 2
	}

	report, err := Execute(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return 1
	}

	output, err := Render(report, cfg.Format)
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return 1
	}

	if cfg.OutFile != "" {
		if err := os.MkdirAll(filepath.Dir(cfg.OutFile), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "Error: unable to create output directory: %v\n", err)
			return 1
		}
		if err := os.WriteFile(cfg.OutFile, []byte(output), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "Error: unable to write output: %v\n", err)
			return 1
		}
		_, _ = io.WriteString(os.Stdout, cfg.OutFile+"\n")
		return 0
	}

	_, _ = io.WriteString(os.Stdout, output)
	if !strings.HasSuffix(output, "\n") {
		_, _ = io.WriteString(os.Stdout, "\n")
	}
	return 0
}

func parseArgs(args []string) (Config, error) {
	var cfg Config
	cfg.Direction = DirectionNone
	cfg.Depth = 2
	cfg.MaxNodes = 100
	cfg.Format = FormatMarkdown
	cfg.InitTimeout = 15 * time.Second
	cfg.IndexTimeout = 120 * time.Second
	cfg.RequestTimeout = 30 * time.Second
	cfg.TraversalTimeout = 60 * time.Second
	cfg.LockWait = 30 * time.Second

	fs := flag.NewFlagSet("code-laser", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var (
		upstream           bool
		downstream         bool
		both               bool
		jsonOut            bool
		mdOut              bool
		compactOut         bool
		includeExternal    bool
		includeReads       bool
		includeWrites      bool
		includeVariables   bool
		includeProjectName bool
		noLimitations      bool
		showAbsPath        bool
		noFallback         bool
		debug              bool
		depth              int
		maxNodes           int
		outFile            string
		format             string
		initTimeout        time.Duration
		indexTimeout       time.Duration
		requestTimeout     time.Duration
		traversalTimeout   time.Duration
		lockWait           time.Duration
	)

	fs.BoolVar(&upstream, "upstream", false, "show upstream callers")
	fs.BoolVar(&downstream, "downstream", false, "show downstream calls")
	fs.BoolVar(&both, "both", false, "show both upstream and downstream")
	fs.IntVar(&depth, "depth", 2, "recursive depth")
	fs.IntVar(&maxNodes, "max-nodes", 100, "maximum traversed nodes")
	fs.StringVar(&outFile, "out", "", "write output to file")
	fs.StringVar(&format, "format", "markdown", "output format: markdown|json|compact")
	fs.BoolVar(&jsonOut, "json", false, "alias for --format json")
	fs.BoolVar(&mdOut, "md", false, "alias for --format markdown")
	fs.BoolVar(&compactOut, "compact", false, "alias for --format compact")
	fs.BoolVar(&includeExternal, "include-external", false, "include external/stdlib/third-party symbols")
	fs.BoolVar(&includeReads, "read", false, "alias for --reads")
	fs.BoolVar(&includeReads, "reads", false, "include variable and field reads in the target function")
	fs.BoolVar(&includeWrites, "write", false, "alias for --writes")
	fs.BoolVar(&includeWrites, "writes", false, "include variable and field writes in the target function")
	fs.BoolVar(&includeVariables, "variables", false, "include both reads and writes in the target function")
	fs.BoolVar(&includeProjectName, "project-name", false, "include detected project name in the report")
	fs.BoolVar(&noLimitations, "no-limitations", false, "omit the limitations section from output")
	fs.BoolVar(&showAbsPath, "show-abs-path", false, "show absolute file paths instead of compact basenames")
	fs.BoolVar(&noFallback, "no-fallback", false, "fail if LSP call hierarchy fails instead of source fallback")
	fs.BoolVar(&debug, "debug", false, "enable debug tracing and verbose language-server diagnostics")
	fs.DurationVar(&initTimeout, "init-timeout", cfg.InitTimeout, "LSP process spawn + initialize timeout")
	fs.DurationVar(&indexTimeout, "index-timeout", cfg.IndexTimeout, "language server indexing readiness timeout")
	fs.DurationVar(&requestTimeout, "request-timeout", cfg.RequestTimeout, "per-LSP request timeout")
	fs.DurationVar(&traversalTimeout, "traversal-timeout", cfg.TraversalTimeout, "call-graph traversal timeout")
	fs.DurationVar(&lockWait, "lock-wait", cfg.LockWait, "max wait for java workspace lock before alternate workspace")

	flagArgs, inputArg := normalizeArgs(args)
	if err := fs.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return cfg, errHelp
		}
		return cfg, errors.New(usageError())
	}

	if inputArg == "" {
		return cfg, errors.New(usageError())
	}

	input := inputArg
	if !strings.Contains(input, ":") {
		return cfg, errors.New(usageError())
	}

	cfg.Input = input
	cfg.Depth = depth
	cfg.MaxNodes = maxNodes
	cfg.OutFile = outFile
	cfg.IncludeExternal = includeExternal
	cfg.IncludeReads = includeReads || includeVariables
	cfg.IncludeWrites = includeWrites || includeVariables
	cfg.IncludeProjectName = includeProjectName
	cfg.NoLimitations = noLimitations
	cfg.ShowAbsPath = showAbsPath
	cfg.NoFallback = noFallback
	cfg.InitTimeout = initTimeout
	cfg.IndexTimeout = indexTimeout
	cfg.RequestTimeout = requestTimeout
	cfg.TraversalTimeout = traversalTimeout
	cfg.LockWait = lockWait
	cfg.Debug = debug || os.Getenv("LASER_DEBUG") == "1" || strings.EqualFold(os.Getenv("LASER_DEBUG"), "true")

	if cfg.Depth < 1 {
		return cfg, fmt.Errorf("Error: --depth must be >= 1")
	}
	if cfg.MaxNodes < 1 {
		return cfg, fmt.Errorf("Error: --max-nodes must be >= 1")
	}
	if !isPositiveDuration(cfg.InitTimeout) || !isPositiveDuration(cfg.IndexTimeout) || !isPositiveDuration(cfg.RequestTimeout) || !isPositiveDuration(cfg.TraversalTimeout) || !isPositiveDuration(cfg.LockWait) {
		return cfg, fmt.Errorf("Error: timeout values must be > 0")
	}

	if both || (upstream && downstream) {
		cfg.Direction = DirectionBoth
	} else if upstream {
		cfg.Direction = DirectionUpstream
	} else if downstream {
		cfg.Direction = DirectionDownstream
	} else {
		cfg.Direction = DirectionNone
	}

	if jsonOut {
		format = "json"
	}
	if mdOut {
		format = "markdown"
	}
	if compactOut {
		format = "compact"
	}

	switch strings.ToLower(format) {
	case "markdown", "md":
		cfg.Format = FormatMarkdown
	case "json":
		cfg.Format = FormatJSON
	case "compact":
		cfg.Format = FormatCompact
	default:
		return cfg, fmt.Errorf("Error: unsupported format %q (supported: markdown, json, compact)", format)
	}

	return cfg, nil
}

func isPositiveDuration(v time.Duration) bool {
	return v > 0
}

func usageError() string {
	return "Error: expected input format <file>:<line>\nExample: code-laser main.go:145"
}

func helpText() string {
	return strings.TrimSpace(`code-laser - source-line call/dependency slice

Usage:
  code-laser <file>:<line> [flags]

Examples:
  code-laser main.go:145
  code-laser src/main/java/App.java:42 --upstream --read --write
  code-laser src/main/java/App.java:42 --downstream --show-abs-path --no-limitations

Direction:
  --upstream            Show callers of the target symbol.
  --downstream          Show calls made by the target symbol.
  --both                Show both directions.
                        Without a direction flag, no call tree is expanded.

Variable analysis:
  --read, --reads       Include variable and field reads in the target function.
  --write, --writes     Include variable and field writes in the target function.
  --variables           Include both reads and writes.

Output:
  --format markdown     Output format: markdown, json, or compact. Default: markdown.
  --md                  Alias for --format markdown.
  --json                Alias for --format json.
  --compact             Compact output for LLM context.
  --out <file>          Write output to a file.
  --project-name        Include the detected project name in the report.
  --show-abs-path       Show full absolute paths for files.
  --no-limitations      Omit the limitations section.

Graph limits:
  --depth <n>           Recursive call depth. Default: 2.
  --max-nodes <n>       Maximum traversed nodes. Default: 100.
  --include-external    Include external/stdlib/third-party symbols.

Java/JDTLS stability:
  --init-timeout <d>       LSP spawn + initialize timeout. Default: 15s.
  --index-timeout <d>      Indexing readiness timeout. Default: 120s.
  --request-timeout <d>    Per-LSP request timeout. Default: 30s.
  --traversal-timeout <d>  Total call-graph traversal timeout. Default: 60s.
  --lock-wait <d>          Wait for cached jdtls workspace lock. Default: 30s.
  --no-fallback            Fail if LSP fails instead of source-only fallback.
  --debug                  Write debug trace to temp file. Also enabled by LASER_DEBUG=1.

Supported languages:
  go, rust, typescript, javascript, java
`) + "\n"
}

func normalizeArgs(args []string) ([]string, string) {
	valueFlags := map[string]struct{}{
		"-depth": {}, "--depth": {},
		"-max-nodes": {}, "--max-nodes": {},
		"-out": {}, "--out": {},
		"-format": {}, "--format": {},
		"-init-timeout": {}, "--init-timeout": {},
		"-index-timeout": {}, "--index-timeout": {},
		"-request-timeout": {}, "--request-timeout": {},
		"-traversal-timeout": {}, "--traversal-timeout": {},
		"-lock-wait": {}, "--lock-wait": {},
	}
	var flagArgs []string
	input := ""
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "-") {
			flagArgs = append(flagArgs, arg)
			name := arg
			if eq := strings.Index(arg, "="); eq >= 0 {
				name = arg[:eq]
			}
			if _, ok := valueFlags[name]; ok && !strings.Contains(arg, "=") && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
			continue
		}
		if input == "" {
			input = arg
			continue
		}
		flagArgs = append(flagArgs, arg)
	}
	return flagArgs, input
}
