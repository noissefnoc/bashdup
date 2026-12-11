// Package directive parses and validates # bashdup:* comment directives from a parsed shell AST.
package directive

import (
	"fmt"
	"sort"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// DiagnosticKind categorizes directive validation errors.
type DiagnosticKind string

const (
	DiagMissingReason     DiagnosticKind = "missing_reason"
	DiagUnknownDirective  DiagnosticKind = "unknown_directive"
	DiagInvalidSyntax     DiagnosticKind = "invalid_syntax"
	DiagUnclosedRange     DiagnosticKind = "unclosed_ignore_start"
	DiagUnmatchedEnd      DiagnosticKind = "unmatched_ignore_end"
	DiagDanglingDirective DiagnosticKind = "dangling_directive"
	DiagCopiedFromNotFunc DiagnosticKind = "copied_from_not_func"
)

// Diagnostic represents a directive syntax or policy violation.
type Diagnostic struct {
	File    string         `json:"file"`
	Line    int            `json:"line"`
	Kind    DiagnosticKind `json:"kind"`
	Message string         `json:"message"`
}

// LineRange represents an inclusive 1-based line interval [Start, End].
type LineRange struct {
	Start  int
	End    int
	Reason string
}

// CopiedFromRef represents a # bashdup:copied-from directive attached to a function.
type CopiedFromRef struct {
	File       string
	Line       int
	Stmt       *syntax.Stmt
	Func       *syntax.FuncDecl
	OriginRaw  string
	OriginPath string
	OriginFunc string
	Reason     string
}

// FileDirectives aggregates all directive effects and diagnostics for a single file.
type FileDirectives struct {
	File         string
	IgnoreFile   bool
	IgnoreCount  int
	IgnoreRanges []LineRange
	IgnoredStmts map[*syntax.Stmt]bool
	CopiedFroms  []CopiedFromRef
	Diagnostics  []Diagnostic
}

// Options configures directive analysis.
type Options struct {
	RequireReason bool
}

type commentItem struct {
	comment syntax.Comment
	owner   *syntax.Stmt // non-nil when found in Stmt.Comments
}

// Parse extracts and validates all # bashdup:* directives from astFile.
func Parse(filePath string, astFile *syntax.File, opts Options) *FileDirectives {
	fd := &FileDirectives{
		File:         filePath,
		IgnoredStmts: make(map[*syntax.Stmt]bool),
	}

	if astFile == nil {
		return fd
	}

	// Collect all statements and map comments attached directly to statements.
	var allStmts []*syntax.Stmt
	commentOwners := make(map[uint]*syntax.Stmt)

	syntax.Walk(astFile, func(n syntax.Node) bool {
		stmt, ok := n.(*syntax.Stmt)
		if !ok {
			return true
		}
		allStmts = append(allStmts, stmt)
		for _, c := range stmt.Comments {
			commentOwners[c.Hash.Offset()] = stmt
		}
		return true
	})

	// Collect every syntax.Comment anywhere in the AST (including File.Last, Block.Last, etc.).
	var comments []commentItem
	seenComment := make(map[uint]bool)
	syntax.Walk(astFile, func(n syntax.Node) bool {
		c, ok := n.(*syntax.Comment)
		if !ok {
			return true
		}
		off := c.Hash.Offset()
		if seenComment[off] {
			return true
		}
		seenComment[off] = true
		comments = append(comments, commentItem{
			comment: *c,
			owner:   commentOwners[off],
		})
		return true
	})

	sort.Slice(comments, func(i, j int) bool {
		return comments[i].comment.Hash.Offset() < comments[j].comment.Hash.Offset()
	})
	sort.Slice(allStmts, func(i, j int) bool {
		return allStmts[i].Pos().Offset() < allStmts[j].Pos().Offset()
	})

	type openRange struct {
		line   int
		reason string
	}
	var rangeStack []openRange

	for _, item := range comments {
		trimmed := strings.TrimSpace(item.comment.Text)
		if !strings.HasPrefix(trimmed, "bashdup:") {
			continue
		}
		rest := strings.TrimPrefix(trimmed, "bashdup:")
		lineNum := int(item.comment.Hash.Line())

		cmd, argStr := splitFirstToken(rest)
		switch cmd {
		case "ignore-file":
			reason, err := parseReasonOnly(argStr)
			if err != nil {
				fd.addDiag(lineNum, DiagInvalidSyntax, fmt.Sprintf("invalid ignore-file directive: %v", err))
				continue
			}
			if opts.RequireReason && reason == "" {
				fd.addDiag(lineNum, DiagMissingReason, "bashdup:ignore-file requires reason=\"...\"")
			}
			fd.IgnoreFile = true
			fd.IgnoreCount++

		case "ignore":
			reason, err := parseReasonOnly(argStr)
			if err != nil {
				fd.addDiag(lineNum, DiagInvalidSyntax, fmt.Sprintf("invalid ignore directive: %v", err))
				continue
			}
			if opts.RequireReason && reason == "" {
				fd.addDiag(lineNum, DiagMissingReason, "bashdup:ignore requires reason=\"...\"")
			}
			target := resolveTargetStmt(item, allStmts)
			if target == nil {
				fd.addDiag(lineNum, DiagDanglingDirective, "bashdup:ignore has no following statement to attach to")
				continue
			}
			fd.IgnoredStmts[target] = true
			fd.IgnoreCount++

		case "ignore-start":
			reason, err := parseReasonOnly(argStr)
			if err != nil {
				fd.addDiag(lineNum, DiagInvalidSyntax, fmt.Sprintf("invalid ignore-start directive: %v", err))
				continue
			}
			if opts.RequireReason && reason == "" {
				fd.addDiag(lineNum, DiagMissingReason, "bashdup:ignore-start requires reason=\"...\"")
			}
			fd.IgnoreCount++
			rangeStack = append(rangeStack, openRange{line: lineNum, reason: reason})

		case "ignore-end":
			if strings.TrimSpace(argStr) != "" {
				if _, err := parseReasonOnly(argStr); err != nil {
					fd.addDiag(lineNum, DiagInvalidSyntax, fmt.Sprintf("invalid ignore-end directive: %v", err))
					continue
				}
			}
			if len(rangeStack) == 0 {
				fd.addDiag(lineNum, DiagUnmatchedEnd, "bashdup:ignore-end without matching bashdup:ignore-start")
				continue
			}
			top := rangeStack[len(rangeStack)-1]
			rangeStack = rangeStack[:len(rangeStack)-1]
			fd.IgnoreRanges = append(fd.IgnoreRanges, LineRange{
				Start:  top.line,
				End:    lineNum,
				Reason: top.reason,
			})

		case "copied-from":
			originRaw, reason, err := parseCopiedFromArgs(argStr)
			if err != nil {
				fd.addDiag(lineNum, DiagInvalidSyntax, fmt.Sprintf("invalid copied-from directive: %v", err))
				continue
			}
			hashIdx := strings.LastIndex(originRaw, "#")
			if hashIdx <= 0 || hashIdx >= len(originRaw)-1 {
				fd.addDiag(lineNum, DiagInvalidSyntax, fmt.Sprintf("copied-from target %q must be in <path>#<func_name> format", originRaw))
				continue
			}
			originPath := originRaw[:hashIdx]
			originFunc := originRaw[hashIdx+1:]

			target := resolveTargetStmt(item, allStmts)
			if target == nil {
				fd.addDiag(lineNum, DiagDanglingDirective, "bashdup:copied-from has no following function declaration")
				continue
			}
			fn, ok := target.Cmd.(*syntax.FuncDecl)
			if !ok {
				fd.addDiag(lineNum, DiagCopiedFromNotFunc, "bashdup:copied-from must be attached to a function declaration")
				continue
			}
			// Exclude copied-from function from normal clone reporting; drift checker validates it instead.
			fd.IgnoredStmts[target] = true
			fd.CopiedFroms = append(fd.CopiedFroms, CopiedFromRef{
				File:       filePath,
				Line:       lineNum,
				Stmt:       target,
				Func:       fn,
				OriginRaw:  originRaw,
				OriginPath: originPath,
				OriginFunc: originFunc,
				Reason:     reason,
			})

		default:
			fd.addDiag(lineNum, DiagUnknownDirective, fmt.Sprintf("unknown bashdup directive %q", cmd))
		}
	}

	for _, open := range rangeStack {
		fd.addDiag(open.line, DiagUnclosedRange, "bashdup:ignore-start is not closed by bashdup:ignore-end")
	}

	return fd
}

// IsStmtIgnored reports whether stmt should be excluded from clone detection.
func (fd *FileDirectives) IsStmtIgnored(stmt *syntax.Stmt) bool {
	if fd == nil || stmt == nil {
		return false
	}
	if fd.IgnoreFile {
		return true
	}
	if fd.IgnoredStmts[stmt] {
		return true
	}
	startLine := int(stmt.Pos().Line())
	endLine := int(stmt.End().Line())
	return fd.OverlapsIgnoreRange(startLine, endLine)
}

// OverlapsIgnoreRange reports whether [startLine, endLine] overlaps any ignore-start..ignore-end interval.
func (fd *FileDirectives) OverlapsIgnoreRange(startLine, endLine int) bool {
	if fd == nil {
		return false
	}
	for _, r := range fd.IgnoreRanges {
		if startLine <= r.End && endLine >= r.Start {
			return true
		}
	}
	return false
}

func (fd *FileDirectives) addDiag(line int, kind DiagnosticKind, msg string) {
	fd.Diagnostics = append(fd.Diagnostics, Diagnostic{
		File:    fd.File,
		Line:    line,
		Kind:    kind,
		Message: msg,
	})
}

func resolveTargetStmt(item commentItem, allStmts []*syntax.Stmt) *syntax.Stmt {
	if item.owner != nil {
		return item.owner
	}
	commentOff := item.comment.Hash.Offset()
	for _, stmt := range allStmts {
		if stmt.Pos().Offset() > commentOff {
			return stmt
		}
	}
	return nil
}

func splitFirstToken(s string) (string, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", ""
	}
	for i, r := range s {
		if r == ' ' || r == '\t' {
			return s[:i], strings.TrimSpace(s[i:])
		}
	}
	return s, ""
}

func parseReasonOnly(argStr string) (string, error) {
	argStr = strings.TrimSpace(argStr)
	if argStr == "" {
		return "", nil
	}
	reason, rest, err := parseReasonAttr(argStr)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(rest) != "" {
		return "", fmt.Errorf("unexpected trailing token %q", strings.TrimSpace(rest))
	}
	return reason, nil
}

func parseCopiedFromArgs(argStr string) (origin string, reason string, err error) {
	argStr = strings.TrimSpace(argStr)
	if argStr == "" {
		return "", "", fmt.Errorf("missing <path>#<func_name> target")
	}
	origin, rest := splitFirstToken(argStr)
	if strings.HasPrefix(origin, "reason=") {
		return "", "", fmt.Errorf("missing <path>#<func_name> target before reason")
	}
	if rest == "" {
		return origin, "", nil
	}
	reason, err = parseReasonOnly(rest)
	if err != nil {
		return "", "", err
	}
	return origin, reason, nil
}

func parseReasonAttr(s string) (val string, rest string, err error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "reason=") {
		return "", "", fmt.Errorf("expected reason=\"...\", got %q", s)
	}
	s = strings.TrimPrefix(s, "reason=")
	if len(s) == 0 {
		return "", "", fmt.Errorf("empty reason value")
	}
	quote := s[0]
	if quote != '"' && quote != '\'' {
		return "", "", fmt.Errorf("reason value must be quoted")
	}
	var b strings.Builder
	escaped := false
	for i := 1; i < len(s); i++ {
		ch := s[i]
		if escaped {
			b.WriteByte(ch)
			escaped = false
			continue
		}
		if quote == '"' && ch == '\\' {
			escaped = true
			continue
		}
		if ch == quote {
			return strings.TrimSpace(b.String()), s[i+1:], nil
		}
		b.WriteByte(ch)
	}
	return "", "", fmt.Errorf("unterminated quoted reason string")
}
