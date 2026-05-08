package laser

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const version = "0.1.0"

func Run(args []string) int {
	cfg, err := parseArgs(args)
	if err != nil {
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
	cfg.Direction = DirectionBoth
	cfg.Depth = 2
	cfg.MaxNodes = 100
	cfg.Format = FormatMarkdown

	fs := flag.NewFlagSet("code-laser", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var (
		upstream         bool
		downstream       bool
		both             bool
		jsonOut          bool
		mdOut            bool
		includeExternal  bool
		includeReads     bool
		includeWrites    bool
		includeVariables bool
		depth            int
		maxNodes         int
		outFile          string
		format           string
	)

	fs.BoolVar(&upstream, "upstream", false, "show upstream callers")
	fs.BoolVar(&downstream, "downstream", false, "show downstream calls")
	fs.BoolVar(&both, "both", false, "show both upstream and downstream")
	fs.IntVar(&depth, "depth", 2, "recursive depth")
	fs.IntVar(&maxNodes, "max-nodes", 100, "maximum traversed nodes")
	fs.StringVar(&outFile, "out", "", "write output to file")
	fs.StringVar(&format, "format", "markdown", "output format: markdown|json")
	fs.BoolVar(&jsonOut, "json", false, "alias for --format json")
	fs.BoolVar(&mdOut, "md", false, "alias for --format markdown")
	fs.BoolVar(&includeExternal, "include-external", false, "include external/stdlib/third-party symbols")
	fs.BoolVar(&includeReads, "read", false, "alias for --reads")
	fs.BoolVar(&includeReads, "reads", false, "include variable and field reads in the target function")
	fs.BoolVar(&includeWrites, "write", false, "alias for --writes")
	fs.BoolVar(&includeWrites, "writes", false, "include variable and field writes in the target function")
	fs.BoolVar(&includeVariables, "variables", false, "include both reads and writes in the target function")

	flagArgs, inputArg := normalizeArgs(args)
	if err := fs.Parse(flagArgs); err != nil {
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

	if cfg.Depth < 1 {
		return cfg, fmt.Errorf("Error: --depth must be >= 1")
	}
	if cfg.MaxNodes < 1 {
		return cfg, fmt.Errorf("Error: --max-nodes must be >= 1")
	}

	if both || (upstream && downstream) {
		cfg.Direction = DirectionBoth
	} else if upstream {
		cfg.Direction = DirectionUpstream
	} else if downstream {
		cfg.Direction = DirectionDownstream
	} else {
		cfg.Direction = DirectionBoth
	}

	if jsonOut {
		format = "json"
	}
	if mdOut {
		format = "markdown"
	}

	switch strings.ToLower(format) {
	case "markdown", "md":
		cfg.Format = FormatMarkdown
	case "json":
		cfg.Format = FormatJSON
	default:
		return cfg, fmt.Errorf("Error: unsupported format %q (supported: markdown, json)", format)
	}

	return cfg, nil
}

func usageError() string {
	return "Error: expected input format <file>:<line>\nExample: code-laser main.go:145"
}

func normalizeArgs(args []string) ([]string, string) {
	valueFlags := map[string]struct{}{
		"-depth": {}, "--depth": {},
		"-max-nodes": {}, "--max-nodes": {},
		"-out": {}, "--out": {},
		"-format": {}, "--format": {},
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
