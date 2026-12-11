// Package cli implements the bashdup command-line interface and exit code logic.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"

	"github.com/noissefnoc/bashdup/internal/astnorm"
	"github.com/noissefnoc/bashdup/internal/detector"
	"github.com/noissefnoc/bashdup/internal/directive"
	"github.com/noissefnoc/bashdup/internal/discover"
	"github.com/noissefnoc/bashdup/internal/drift"
	"github.com/noissefnoc/bashdup/internal/parser"
	"github.com/noissefnoc/bashdup/internal/report"
)

// Version is the CLI version string, overridable via -ldflags at build time.
var Version = "dev"

func resolveVersion() string {
	if Version != "" && Version != "dev" {
		return Version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

type stringSliceFlag []string

func (s *stringSliceFlag) String() string {
	return strings.Join(*s, ",")
}

func (s *stringSliceFlag) Set(val string) error {
	*s = append(*s, val)
	return nil
}

// Run executes the bashdup CLI and returns the process exit code:
//
//	0: No threshold violation, drift, broken reference, directive violation, or parse error.
//	1: Clones exceed threshold, drift/broken reference found, or directive diagnostic found.
//	2: CLI usage error, file I/O error, or shell script syntax error.
func Run(_ context.Context, args []string, _ io.Reader, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("bashdup", flag.ContinueOnError)
	fs.SetOutput(errOut)

	var (
		modeStr       string
		variantStr    string
		minStmts      int
		minNodes      int
		minLines      int
		threshold     float64
		formatStr     string
		checkDrift    bool
		requireReason bool
		excludes      stringSliceFlag
		showVersion   bool
	)

	fs.StringVar(&modeStr, "mode", "strict", "Comparison mode: strict or normalized")
	fs.StringVar(&variantStr, "variant", "bash", "Shell dialect: bash, posix, mksh, or bats")
	fs.IntVar(&minStmts, "min-stmts", 3, "Minimum recursive statement count")
	fs.IntVar(&minNodes, "min-nodes", 20, "Minimum AST node count")
	fs.IntVar(&minLines, "min-lines", 5, "Minimum line count")
	fs.Float64Var(&threshold, "threshold", 0, "Maximum allowed duplication percentage (0 fails on any clone)")
	fs.StringVar(&formatStr, "format", "text", "Output format: text or json")
	fs.BoolVar(&checkDrift, "check-drift", true, "Validate # bashdup:copied-from references against their origins")
	fs.BoolVar(&requireReason, "require-reason", false, "Require reason=\"...\" on ignore directives")
	fs.Var(&excludes, "exclude", "Exclude glob pattern (repeatable)")
	fs.BoolVar(&showVersion, "version", false, "Print version and exit")
	fs.BoolVar(&showVersion, "v", false, "Print version and exit (shorthand)")

	fs.Usage = func() {
		fmt.Fprintf(errOut, "Usage: bashdup [flags] [paths...]\n\nFlags:\n")
		fs.PrintDefaults()
		fmt.Fprintf(errOut, `
Directives (comment lines in shell scripts):
  # bashdup:ignore [reason="..."]                    Ignore the next statement or function
  # bashdup:ignore-start [reason="..."] ...          Ignore a line range until # bashdup:ignore-end
  # bashdup:ignore-file [reason="..."]               Ignore the entire file
  # bashdup:copied-from <path>#<func> [reason="..."] Exclude from clones and verify against origin
                                                     (relative to file, or leading '/' for repo root)

Exit codes:
  0  Passed (no threshold violation, drift, broken reference, diagnostic, or parse error)
  1  Failed (duplication threshold exceeded, drift/broken reference, or directive diagnostic)
  2  Error (CLI usage error, file I/O error, or shell syntax error)
`)
	}

	positional, err := parseFlagSet(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if showVersion {
		fmt.Fprintf(out, "bashdup %s\n", resolveVersion())
		return 0
	}

	mode, err := astnorm.ParseMode(modeStr)
	if err != nil {
		fmt.Fprintf(errOut, "bashdup: %v\n", err)
		return 2
	}
	variant, err := parser.ParseVariant(variantStr)
	if err != nil {
		fmt.Fprintf(errOut, "bashdup: %v\n", err)
		return 2
	}
	format := strings.ToLower(strings.TrimSpace(formatStr))
	if format != "text" && format != "json" {
		fmt.Fprintf(errOut, "bashdup: unsupported format %q (supported: text, json)\n", formatStr)
		return 2
	}
	if minStmts < 1 || minNodes < 1 || minLines < 1 {
		fmt.Fprintf(errOut, "bashdup: --min-stmts, --min-nodes, and --min-lines must be >= 1\n")
		return 2
	}
	if threshold < 0 || threshold > 100 {
		fmt.Fprintf(errOut, "bashdup: --threshold must be between 0 and 100\n")
		return 2
	}

	paths, err := discover.Discover(positional, discover.Options{
		Variant:  strings.ToLower(strings.TrimSpace(variantStr)),
		Excludes: excludes,
	})
	if err != nil {
		fmt.Fprintf(errOut, "bashdup: %v\n", err)
		return 2
	}

	store := parser.NewFileStore(variant)
	var (
		detInputs       []detector.FileInput
		driftInputs     []drift.FileEntry
		diagnostics     []directive.Diagnostic
		parseErrors     []report.ParseError
		ignoredCount    int
		copiedFromCount int
	)

	for _, p := range paths {
		pf, loadErr := store.Load(p)
		if loadErr != nil {
			parseErrors = append(parseErrors, report.ParseError{
				File:  p,
				Error: loadErr.Error(),
			})
			continue
		}
		fd := directive.Parse(pf.Path, pf.AST, directive.Options{
			RequireReason: requireReason,
		})
		ignoredCount += fd.IgnoreCount
		if !fd.IgnoreFile {
			copiedFromCount += len(fd.CopiedFroms)
		}
		diagnostics = append(diagnostics, fd.Diagnostics...)
		detInputs = append(detInputs, detector.FileInput{File: pf, Directives: fd})
		driftInputs = append(driftInputs, drift.FileEntry{File: pf, Directives: fd})
	}

	detReport := detector.Detect(detInputs, detector.Options{
		Mode:     mode,
		MinStmts: minStmts,
		MinNodes: minNodes,
		MinLines: minLines,
	})

	var driftIssues []drift.Issue
	if checkDrift {
		cwd, _ := os.Getwd()
		driftIssues = drift.Check(driftInputs, store, variant, cwd)
	}

	driftCount := 0
	brokenRefCount := 0
	for _, di := range driftIssues {
		if di.Status == drift.StatusBrokenRef {
			brokenRefCount++
		} else {
			driftCount++
		}
	}

	thresholdExceeded := false
	if threshold == 0 {
		thresholdExceeded = len(detReport.Clones) > 0
	} else {
		thresholdExceeded = detReport.DuplicationPercent > threshold
	}

	var failureReasons []string
	if len(parseErrors) > 0 {
		failureReasons = append(failureReasons, report.FailureParseError)
	}
	if thresholdExceeded {
		failureReasons = append(failureReasons, report.FailureThresholdExceeded)
	}
	if driftCount > 0 {
		failureReasons = append(failureReasons, report.FailureDriftDetected)
	}
	if brokenRefCount > 0 {
		failureReasons = append(failureReasons, report.FailureBrokenReference)
	}
	if len(diagnostics) > 0 {
		failureReasons = append(failureReasons, report.FailureDirectiveViolation)
	}

	res := report.Result{
		Passed:         len(failureReasons) == 0,
		FailureReasons: failureReasons,
		Mode:           string(mode),
		Variant:        strings.ToLower(strings.TrimSpace(variantStr)),
		Threshold:      threshold,
		Summary: report.Summary{
			FilesScanned:       detReport.TotalFiles,
			EffectiveLines:     detReport.TotalEffectiveLines,
			DuplicatedLines:    detReport.DuplicatedLines,
			DuplicationPercent: detReport.DuplicationPercent,
			CloneGroups:        len(detReport.Clones),
			IgnoredCount:       ignoredCount,
			CopiedFromCount:    copiedFromCount,
			DriftCount:         driftCount,
			BrokenRefCount:     brokenRefCount,
			DiagnosticCount:    len(diagnostics),
			ParseErrorCount:    len(parseErrors),
		},
		Clones:      detReport.Clones,
		Drifts:      driftIssues,
		Diagnostics: diagnostics,
		ParseErrors: parseErrors,
	}

	var fmtErr error
	switch format {
	case "json":
		fmtErr = report.FormatJSON(out, res)
	default:
		fmtErr = report.FormatText(out, res)
	}
	if fmtErr != nil {
		fmt.Fprintf(errOut, "bashdup: failed to write output: %v\n", fmtErr)
		return 2
	}

	if len(parseErrors) > 0 {
		return 2
	}
	if !res.Passed {
		return 1
	}
	return 0
}

// parseFlagSet allows flags to appear after positional arguments while preserving "--" semantics.
func parseFlagSet(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for len(args) > 0 {
		if args[0] == "--" {
			positional = append(positional, args[1:]...)
			break
		}
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		// Check whether flag.FlagSet stopped because it consumed "--".
		consumed := len(args) - len(rest)
		if consumed > 0 && args[consumed-1] == "--" {
			positional = append(positional, rest...)
			break
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
	return positional, nil
}
