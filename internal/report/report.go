// Package report formats bashdup analysis results as human-readable text or JSON.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/noissefnoc/bashdup/internal/detector"
	"github.com/noissefnoc/bashdup/internal/directive"
	"github.com/noissefnoc/bashdup/internal/drift"
)

// Machine-readable failure reason identifiers reported in JSON output.
const (
	FailureParseError         = "parse_error"
	FailureThresholdExceeded  = "duplication_threshold_exceeded"
	FailureDriftDetected      = "drift_detected"
	FailureBrokenReference    = "broken_reference"
	FailureDirectiveViolation = "directive_violation"
)

// ParseError records a syntax or I/O failure for a specific file.
type ParseError struct {
	File  string `json:"file"`
	Error string `json:"error"`
}

// Summary provides aggregate metrics for an analysis run.
type Summary struct {
	FilesScanned       int     `json:"files_scanned"`
	EffectiveLines     int     `json:"effective_lines"`
	DuplicatedLines    int     `json:"duplicated_lines"`
	DuplicationPercent float64 `json:"duplication_percent"`
	CloneGroups        int     `json:"clone_groups"`
	IgnoredCount       int     `json:"ignored_count"`
	CopiedFromCount    int     `json:"copied_from_count"`
	DriftCount         int     `json:"drift_count"`
	BrokenRefCount     int     `json:"broken_ref_count"`
	DiagnosticCount    int     `json:"diagnostic_count"`
	ParseErrorCount    int     `json:"parse_error_count"`
}

// Result is the complete structured output of a bashdup run.
type Result struct {
	Passed         bool                   `json:"passed"`
	FailureReasons []string               `json:"failure_reasons"`
	Mode           string                 `json:"mode"`
	Variant        string                 `json:"variant"`
	Threshold      float64                `json:"threshold"`
	Summary        Summary                `json:"summary"`
	Clones         []detector.Clone       `json:"clones"`
	Drifts         []drift.Issue          `json:"drifts"`
	Diagnostics    []directive.Diagnostic `json:"diagnostics"`
	ParseErrors    []ParseError           `json:"parse_errors"`
}

// Normalize ensures nil slices serialize as empty JSON arrays and rounds DuplicationPercent cleanly.
func (r *Result) Normalize() {
	if r.FailureReasons == nil {
		r.FailureReasons = []string{}
	}
	if r.Clones == nil {
		r.Clones = []detector.Clone{}
	}
	if r.Drifts == nil {
		r.Drifts = []drift.Issue{}
	}
	if r.Diagnostics == nil {
		r.Diagnostics = []directive.Diagnostic{}
	}
	if r.ParseErrors == nil {
		r.ParseErrors = []ParseError{}
	}
	r.Summary.DuplicationPercent = math.Round(r.Summary.DuplicationPercent*100) / 100
}

// FormatJSON writes the result as indented JSON.
func FormatJSON(w io.Writer, res Result) error {
	res.Normalize()
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(res)
}

// FormatText writes a concise human-readable report.
func FormatText(w io.Writer, res Result) error {
	res.Normalize()
	var b strings.Builder

	if len(res.Clones) > 0 {
		fmt.Fprintf(&b, "Clones (%d groups):\n", len(res.Clones))
		for _, c := range res.Clones {
			fmt.Fprintf(&b, "  #%d [%s] (%d lines, %d stmts, %d nodes, hash=%s)\n",
				c.ID, c.Kind, c.LineCount, c.StmtCount, c.NodeCount, c.Hash)
			for _, occ := range c.Occurrences {
				if occ.FuncName != "" {
					fmt.Fprintf(&b, "    - %s:%d-%d (func %s)\n", occ.File, occ.StartLine, occ.EndLine, occ.FuncName)
				} else {
					fmt.Fprintf(&b, "    - %s:%d-%d\n", occ.File, occ.StartLine, occ.EndLine)
				}
			}
		}
		b.WriteString("\n")
	}

	if len(res.Drifts) > 0 {
		fmt.Fprintf(&b, "Copied-From Issues (%d):\n", len(res.Drifts))
		for _, d := range res.Drifts {
			label := "DRIFT"
			if d.Status == drift.StatusBrokenRef {
				label = "BROKEN REF"
			}
			fmt.Fprintf(&b, "  [%s] %s:%d (func %s -> %s)\n", label, d.File, d.Line, d.FuncName, d.OriginRef)
			fmt.Fprintf(&b, "    %s\n", d.Message)
			if d.Diff != "" {
				for _, line := range strings.Split(d.Diff, "\n") {
					fmt.Fprintf(&b, "    %s\n", line)
				}
			}
		}
		b.WriteString("\n")
	}

	if len(res.Diagnostics) > 0 {
		fmt.Fprintf(&b, "Directive Diagnostics (%d):\n", len(res.Diagnostics))
		for _, diag := range res.Diagnostics {
			fmt.Fprintf(&b, "  [%s] %s:%d: %s\n", diag.Kind, diag.File, diag.Line, diag.Message)
		}
		b.WriteString("\n")
	}

	if len(res.ParseErrors) > 0 {
		fmt.Fprintf(&b, "Parse Errors (%d):\n", len(res.ParseErrors))
		for _, pe := range res.ParseErrors {
			fmt.Fprintf(&b, "  %s: %s\n", pe.File, pe.Error)
		}
		b.WriteString("\n")
	}

	fmt.Fprintf(&b, "Summary: files=%d effective_lines=%d duplicated_lines=%d (%.2f%%, threshold=%.2f%%) clones=%d ignored=%d copied_from=%d drifts=%d broken_refs=%d diagnostics=%d parse_errors=%d\n",
		res.Summary.FilesScanned,
		res.Summary.EffectiveLines,
		res.Summary.DuplicatedLines,
		res.Summary.DuplicationPercent,
		res.Threshold,
		res.Summary.CloneGroups,
		res.Summary.IgnoredCount,
		res.Summary.CopiedFromCount,
		res.Summary.DriftCount,
		res.Summary.BrokenRefCount,
		res.Summary.DiagnosticCount,
		res.Summary.ParseErrorCount,
	)

	_, err := io.WriteString(w, b.String())
	return err
}
