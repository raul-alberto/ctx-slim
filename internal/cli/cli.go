// Package cli implements the ctx-slim command line: argument parsing, status
// output, and the pack, plan, init and version commands.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/raul-alberto/ctx-slim/internal/clipboard"
	"github.com/raul-alberto/ctx-slim/internal/config"
	"github.com/raul-alberto/ctx-slim/internal/discovery"
	"github.com/raul-alberto/ctx-slim/internal/pipeline"
	"github.com/raul-alberto/ctx-slim/internal/rendering"
)

// Version is the application version; override with
// -ldflags "-X github.com/raul-alberto/ctx-slim/internal/cli.Version=1.2.3".
var Version = "0.1.0"

// Exit codes.
const (
	ExitOK        = 0
	ExitError     = 1
	ExitUsage     = 2
	ExitClipboard = 3 // output was produced but could not be copied
	ExitInterrupt = 130
)

// Deps are the injectable collaborators.
type Deps struct {
	Clipboard clipboard.Clipboard
	Stdin     io.Reader
	Stdout    io.Writer
	Stderr    io.Writer
}

const maxTaskFile = 1 << 20

const topUsage = `ctx-slim - build a compact, relevant context package for AI-assisted debugging.

Runs fully offline: no AI service, no network, no telemetry, no code execution.

Usage:
  ctx-slim <command> [flags]

Commands:
  pack      Analyze the project and copy a context package to the clipboard
  plan      Show what pack would select, without copying or writing anything
  init      Create an example .ctx-slimignore file
  version   Print the version
  help      Show help (ctx-slim help <command>)

Examples:
  ctx-slim pack --task "The login endpoint returns HTTP 500 for valid credentials"
  ctx-slim plan --task-file error.log --budget 6000
  ctx-slim pack --task "Fix auth" --stdout --mode skeleton
`

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// Run executes ctx-slim and returns the process exit code.
func Run(ctx context.Context, args []string, d Deps) int {
	if len(args) == 0 {
		fmt.Fprint(d.Stderr, topUsage)
		return ExitUsage
	}
	switch args[0] {
	case "pack":
		return runPack(ctx, args[1:], d, false)
	case "plan":
		return runPack(ctx, args[1:], d, true)
	case "init":
		return runInit(args[1:], d)
	case "version", "--version", "-version", "-v":
		fmt.Fprintf(d.Stdout, "ctx-slim v%s\n", Version)
		return ExitOK
	case "help", "--help", "-h", "-help":
		if len(args) > 1 {
			switch args[1] {
			case "pack", "plan", "init":
				return Run(ctx, []string{args[1], "--help"}, d)
			}
		}
		fmt.Fprint(d.Stdout, topUsage)
		return ExitOK
	}
	fmt.Fprintf(d.Stderr, "Error: unknown command %q.\n\n%s", args[0], topUsage)
	return ExitUsage
}

type parsed struct {
	opts  config.Options
	mode  string
	form  string
	incl  multiFlag
	excl  multiFlag
	fs    *flag.FlagSet
	isOut bool
}

func newFlags(name string, d Deps, forPack bool) *parsed {
	p := &parsed{opts: config.Default()}
	fs := flag.NewFlagSet("ctx-slim "+name, flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	o := &p.opts
	fs.StringVar(&o.Root, "root", ".", "project root directory")
	fs.StringVar(&o.Task, "task", "", "description of the problem (text, error message, stack trace)")
	fs.StringVar(&o.TaskFile, "task-file", "", "read the task from a file ('-' reads stdin)")
	fs.IntVar(&o.Budget, "budget", config.DefaultBudget, "token budget for the whole package (estimated)")
	fs.StringVar(&p.mode, "mode", string(config.ModeBalanced), "extraction mode: skeleton, balanced or full")
	fs.IntVar(&o.ContextLines, "context-lines", config.DefaultContextLines, "lines of context around reported error locations")
	fs.IntVar(&o.Depth, "depth", config.DefaultDepth, "dependency expansion depth (0 disables)")
	fs.IntVar(&o.TopFiles, "top-files", config.DefaultTopFiles, "maximum number of files to select")
	fs.Var(&p.incl, "include", "re-include paths excluded by default or by .ctx-slimignore (repeatable; never overrides secret protection)")
	fs.Var(&p.excl, "exclude", "exclude paths matching a .gitignore-style pattern (repeatable)")
	fs.StringVar(&p.form, "format", string(config.FormatMarkdown), "output format: markdown or json")
	fs.BoolVar(&o.Verbose, "verbose", false, "print additional diagnostics (never secrets)")
	fs.Int64Var(&o.MaxFileSize, "max-file-size", config.DefaultMaxFileSize, "skip files larger than this many bytes")
	fs.IntVar(&o.MaxFiles, "max-files", config.DefaultMaxFiles, "maximum number of files to scan")
	fs.IntVar(&o.MaxDirDepth, "max-depth", config.DefaultMaxDirDepth, "maximum directory depth to scan")
	fs.Int64Var(&o.MaxScanBytes, "max-scan-bytes", config.DefaultMaxScanBytes, "maximum total bytes to read while scanning")
	if forPack {
		fs.StringVar(&o.Out, "out", "", "write the package to this file (skips the clipboard)")
		fs.BoolVar(&o.Stdout, "stdout", false, "print the package to stdout (skips the clipboard)")
		fs.BoolVar(&o.NoClipboard, "no-clipboard", false, "do not copy to the clipboard (requires --stdout or --out)")
	}
	fs.Usage = func() {
		fmt.Fprintf(d.Stderr, "Usage:\n  ctx-slim %s --task \"Describe the problem\" [flags]\n\nFlags:\n", name)
		fs.PrintDefaults()
	}
	p.fs = fs
	return p
}

func usageErr(d Deps, name, msg string) int {
	fmt.Fprintf(d.Stderr, "Error: %s\n\nUsage:\n  ctx-slim %s --task \"Describe the problem\"\n  ctx-slim %s --task-file error.log\n", msg, name, name)
	return ExitUsage
}

func readTask(o config.Options, d Deps) (string, error) {
	if o.TaskFile == "" {
		return o.Task, nil
	}
	var r io.Reader = d.Stdin
	if o.TaskFile != "-" {
		f, err := os.Open(o.TaskFile)
		if err != nil {
			return "", fmt.Errorf("cannot read --task-file: %w", errors.Unwrap(err))
		}
		defer f.Close()
		r = f
	}
	data, err := io.ReadAll(io.LimitReader(r, maxTaskFile+1))
	if err != nil {
		return "", fmt.Errorf("cannot read task: %w", err)
	}
	if len(data) > maxTaskFile {
		return "", fmt.Errorf("task file is larger than %d bytes; paste only the relevant part", maxTaskFile)
	}
	return string(data), nil
}

func runPack(ctx context.Context, args []string, d Deps, planOnly bool) int {
	name := "pack"
	if planOnly {
		name = "plan"
	}
	p := newFlags(name, d, !planOnly)
	if err := p.fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}
	if p.fs.NArg() > 0 {
		return usageErr(d, name, fmt.Sprintf("unexpected argument %q (flags must be written as --flag value)", p.fs.Arg(0)))
	}
	o := p.opts
	o.Include, o.Exclude = p.incl, p.excl
	var err error
	if o.Mode, err = config.ParseMode(p.mode); err != nil {
		return usageErr(d, name, err.Error())
	}
	if o.Format, err = config.ParseFormat(p.form); err != nil {
		return usageErr(d, name, err.Error())
	}
	if err = o.Validate(); err != nil {
		return usageErr(d, name, err.Error())
	}
	if !planOnly && o.NoClipboard && !o.Stdout && o.Out == "" {
		return usageErr(d, name, "--no-clipboard needs --stdout or --out FILE, otherwise the package would be discarded")
	}
	task, err := readTask(o, d)
	if err != nil {
		fmt.Fprintf(d.Stderr, "Error: %v\n", err)
		return ExitUsage
	}
	if strings.TrimSpace(task) == "" {
		return usageErr(d, name, "no task provided.")
	}

	res, err := pipeline.Run(ctx, o, Version, task)
	if err != nil {
		return reportError(d, err)
	}
	if planOnly {
		printPlan(d.Stdout, res, o)
		return ExitOK
	}
	return deliver(ctx, d, res, o)
}

func reportError(d Deps, err error) int {
	var ue *pipeline.UsageError
	switch {
	case errors.Is(err, context.Canceled):
		fmt.Fprintln(d.Stderr, "\n[WARN] Interrupted.")
		return ExitInterrupt
	case errors.As(err, &ue):
		fmt.Fprintf(d.Stderr, "Error: %v\n", err)
		return ExitUsage
	}
	fmt.Fprintf(d.Stderr, "Error: %v\n", err)
	return ExitError
}

func deliver(ctx context.Context, d Deps, res *pipeline.Result, o config.Options) int {
	info := d.Stdout
	if o.Stdout {
		info = d.Stderr // keep stdout clean for the package itself
	}
	code := ExitOK
	if o.Out != "" {
		if err := os.WriteFile(o.Out, []byte(res.Output), 0o644); err != nil {
			fmt.Fprintf(d.Stderr, "Error: cannot write %s: %v\n", o.Out, errors.Unwrap(err))
			return ExitError
		}
	}
	if o.Stdout {
		fmt.Fprint(d.Stdout, res.Output)
	}
	copied := false
	var copyErr error
	if !o.Stdout && o.Out == "" && !o.NoClipboard {
		cctx, cancel := context.WithCancel(ctx)
		copyErr = d.Clipboard.Copy(cctx, res.Output)
		cancel()
		copied = copyErr == nil
		if copyErr != nil {
			code = ExitClipboard
		}
	}
	printSummary(info, res, o)
	for i, w := range res.Doc.Warnings {
		if i >= 5 && !o.Verbose {
			fmt.Fprintf(info, "[WARN] ... and %d more warning(s); use --verbose to see all.\n", len(res.Doc.Warnings)-i)
			break
		}
		fmt.Fprintf(info, "[WARN] %s\n", w)
	}
	if len(res.Doc.Security) > 0 {
		fmt.Fprintln(info, "[WARN] Potential secrets were redacted or sensitive files excluded; see Security Notes in the package.")
	}
	if o.Verbose {
		printVerbose(info, res)
	}
	switch {
	case copied:
		fmt.Fprintln(info, "\n[OK] Context package copied to clipboard.")
	case copyErr != nil:
		fmt.Fprintf(d.Stderr, "\n[ERROR] Could not copy to the clipboard: %v\n", copyErr)
		tmp, werr := os.CreateTemp("", "ctx-slim-*.md")
		if werr == nil {
			_, werr = tmp.WriteString(res.Output)
			tmp.Close()
		}
		if werr == nil {
			fmt.Fprintf(d.Stderr, "[INFO] The package was saved to %s instead.\n", tmp.Name())
		}
		fmt.Fprintln(d.Stderr, "[INFO] Use --stdout or --out context.md to retrieve the package without the clipboard.")
	default:
		if o.Out != "" {
			fmt.Fprintf(info, "\n[OK] Context package written to %s.\n", o.Out)
		}
		if o.Stdout {
			fmt.Fprintln(info, "\n[OK] Context package printed to stdout.")
		}
	}
	return code
}

func printSummary(w io.Writer, res *pipeline.Result, o config.Options) {
	fmt.Fprintf(w, "ctx-slim v%s\n\nRepository analyzed successfully.\n\n", Version)
	row := func(k, v string) { fmt.Fprintf(w, "%-19s%9s\n", k+":", v) }
	row("Files scanned", rendering.Comma(res.Doc.FilesScanned))
	row("Files selected", rendering.Comma(res.Doc.FilesSelected))
	row("Symbols extracted", rendering.Comma(res.Doc.SymbolsIncluded))
	row("Estimated tokens", "~"+rendering.Comma(res.Stats.Tokens))
	row("Budget", rendering.Comma(o.Budget))
	fmt.Fprintf(w, "Estimator: %s (approximate; model-specific tokenization may differ)\n", res.Stats.Estimator)
}

func printVerbose(w io.Writer, res *pipeline.Result) {
	fmt.Fprintf(w, "\n[INFO] Output: %d bytes, %d characters, %d words, %d lines\n", res.Stats.Bytes, res.Stats.Chars, res.Stats.Words, res.Stats.Lines)
	fmt.Fprintf(w, "[INFO] Selection confidence: %s\n", res.Doc.Confidence)
	for i, s := range res.Selected {
		fmt.Fprintf(w, "[INFO] %d. %s (score %d)\n", i+1, s.Entry.File.Path, s.Score)
	}
	for _, e := range res.Doc.Excluded {
		fmt.Fprintf(w, "[INFO] Excluded: %s\n", e)
	}
}

func printPlan(w io.Writer, res *pipeline.Result, o config.Options) {
	fmt.Fprintf(w, "ctx-slim v%s plan (nothing was copied or written)\n\n", Version)
	t := res.Task
	if len(t.Diagnostics) > 0 {
		var ds []string
		for _, d := range t.Diagnostics {
			ds = append(ds, fmt.Sprintf("%s:%d", d.Path, d.Line))
		}
		fmt.Fprintf(w, "Diagnostics found:  %s\n", strings.Join(ds, ", "))
	}
	if len(t.Paths) > 0 {
		fmt.Fprintf(w, "Files named:        %s\n", strings.Join(t.Paths, ", "))
	}
	if len(t.Identifiers) > 0 {
		fmt.Fprintf(w, "Identifiers:        %s\n", strings.Join(t.Identifiers, ", "))
	}
	if len(t.Keywords) > 0 {
		kw := t.Keywords
		if len(kw) > 15 {
			kw = kw[:15]
		}
		fmt.Fprintf(w, "Keywords:           %s\n", strings.Join(kw, ", "))
	}
	fmt.Fprintf(w, "\nSelected files (%d of %d scanned, confidence: %s):\n", len(res.Selected), res.Doc.FilesScanned, res.Doc.Confidence)
	if len(res.Selected) == 0 {
		fmt.Fprintln(w, "  (none reached the relevance threshold; name a file, function or error message)")
	}
	for i, s := range res.Selected {
		fmt.Fprintf(w, "  %d. %s  [score %d]\n", i+1, s.Entry.File.Path, s.Score)
		for j, r := range s.ReasonTexts() {
			if j >= 4 {
				break
			}
			fmt.Fprintf(w, "       - %s\n", r)
		}
		var syms []string
		for _, f := range s.Focus {
			syms = append(syms, s.Entry.Analysis.Symbols[f.Sym].FullName())
		}
		if len(syms) > 0 {
			fmt.Fprintf(w, "       symbols: %s\n", strings.Join(syms, ", "))
		}
	}
	if len(res.Related) > 0 {
		fmt.Fprintln(w, "\nRelated symbols (dependency expansion):")
		for _, r := range res.Related {
			fmt.Fprintf(w, "  - %s: %s (%s)\n", r.Entry.File.Path, r.Entry.Analysis.Symbols[r.Sym].FullName(), r.Via)
		}
	}
	if len(res.NearMiss) > 0 {
		fmt.Fprintln(w, "\nNear misses (not selected):")
		for i, s := range res.NearMiss {
			if i >= 5 {
				break
			}
			fmt.Fprintf(w, "  - %s  [score %d]\n", s.Entry.File.Path, s.Score)
		}
	}
	fmt.Fprintf(w, "\nEstimated package size: approximately %s tokens (%s; approximate) of a %s token budget, mode %s.\n",
		rendering.Comma(res.Stats.Tokens), res.Stats.Estimator, rendering.Comma(o.Budget), o.Mode)
	if n := len(res.Pack.Dropped); n > 0 {
		fmt.Fprintf(w, "%d lower-priority item(s) would be omitted to fit the budget.\n", n)
	}
	for _, e := range res.Doc.Excluded {
		fmt.Fprintf(w, "Excluded: %s\n", e)
	}
	for _, wn := range res.Doc.Warnings {
		fmt.Fprintf(w, "[WARN] %s\n", wn)
	}
}

const ignoreTemplate = `# .ctx-slimignore - paths ctx-slim should not analyze.
# Syntax (a subset of .gitignore): '#' comments, blank lines, '*' and '?' wildcards,
# '**' for any number of directories, trailing '/' for directories, leading '/' to
# anchor at the project root, '!' to re-include. The last matching rule wins.
# Nested ignore files are not supported.
#
# Already excluded by default: .git, node_modules, vendor, dist, build, target,
# coverage, .next, .nuxt, .venv, venv, __pycache__, .idea, .cache, binary files,
# archives, generated files, and files that look like they contain secrets
# (.env, *.pem, *.key, id_rsa, ...).

# Examples:
# internal/legacy/**
# *.snapshot
# docs/archive/
# !docs/archive/keep.md
`

func runInit(args []string, d Deps) int {
	fs := flag.NewFlagSet("ctx-slim init", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	root := fs.String("root", ".", "project root directory")
	force := fs.Bool("force", false, "overwrite an existing .ctx-slimignore")
	fs.Usage = func() {
		fmt.Fprint(d.Stderr, "Usage:\n  ctx-slim init [--root DIR] [--force]\n\nFlags:\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}
	abs, err := discovery.ResolveRoot(*root)
	if err != nil {
		fmt.Fprintf(d.Stderr, "Error: %v\n", err)
		return ExitUsage
	}
	target := filepath.Join(abs, pipeline.IgnoreFile)
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if *force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(target, flags, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			fmt.Fprintf(d.Stderr, "Error: %s already exists. Use --force to overwrite it.\n", pipeline.IgnoreFile)
			return ExitError
		}
		fmt.Fprintf(d.Stderr, "Error: cannot create %s: %v\n", pipeline.IgnoreFile, errors.Unwrap(err))
		return ExitError
	}
	defer f.Close()
	if _, err := f.WriteString(ignoreTemplate); err != nil {
		fmt.Fprintf(d.Stderr, "Error: %v\n", err)
		return ExitError
	}
	fmt.Fprintf(d.Stdout, "[OK] Created %s\n", pipeline.IgnoreFile)
	return ExitOK
}
