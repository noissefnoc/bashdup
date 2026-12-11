// Package drift validates # bashdup:copied-from references against their origin functions.
package drift

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/noissefnoc/bashdup/internal/astnorm"
	"github.com/noissefnoc/bashdup/internal/directive"
	"github.com/noissefnoc/bashdup/internal/parser"
	"mvdan.cc/sh/v3/syntax"
)

// Status describes the outcome of a copied-from drift check.
type Status string

const (
	StatusDrift     Status = "drift"
	StatusBrokenRef Status = "broken_reference"
)

// Issue reports a sync drift or broken reference for a copied-from directive.
type Issue struct {
	File       string `json:"file"`
	Line       int    `json:"line"`
	FuncName   string `json:"func_name"`
	OriginRef  string `json:"origin_ref"`
	OriginPath string `json:"origin_path,omitempty"`
	Status     Status `json:"status"`
	Message    string `json:"message"`
	Diff       string `json:"diff,omitempty"`
}

// FileEntry provides parsed file data and directives for drift checking.
type FileEntry struct {
	File       *parser.ParsedFile
	Directives *directive.FileDirectives
}

// Check verifies all # bashdup:copied-from directives using strict AST comparison.
func Check(entries []FileEntry, store *parser.FileStore, variant syntax.LangVariant, cwd string) []Issue {
	var issues []Issue
	repoRootCache := make(map[string]string)

	for _, entry := range entries {
		if entry.File == nil || entry.Directives == nil || entry.Directives.IgnoreFile {
			continue
		}
		for _, cf := range entry.Directives.CopiedFroms {
			issue := checkOne(entry.File, cf, store, variant, cwd, repoRootCache)
			if issue != nil {
				issues = append(issues, *issue)
			}
		}
	}

	return issues
}

func checkOne(
	pf *parser.ParsedFile,
	cf directive.CopiedFromRef,
	store *parser.FileStore,
	variant syntax.LangVariant,
	cwd string,
	repoRootCache map[string]string,
) *Issue {
	copyFuncName := ""
	if cf.Func != nil && cf.Func.Name != nil {
		copyFuncName = cf.Func.Name.Value
	}

	originAbs := resolveOriginPath(pf.AbsPath, cf.OriginPath, cwd, repoRootCache)
	originFile, err := store.Load(originAbs)
	if err != nil {
		return &Issue{
			File:       pf.Path,
			Line:       cf.Line,
			FuncName:   copyFuncName,
			OriginRef:  cf.OriginRaw,
			OriginPath: originAbs,
			Status:     StatusBrokenRef,
			Message:    fmt.Sprintf("cannot load origin file %q: %v", cf.OriginPath, err),
		}
	}

	originStmt, originDecl := parser.FindFunc(originFile, cf.OriginFunc)
	if originStmt == nil || originDecl == nil {
		return &Issue{
			File:       pf.Path,
			Line:       cf.Line,
			FuncName:   copyFuncName,
			OriginRef:  cf.OriginRaw,
			OriginPath: originFile.Path,
			Status:     StatusBrokenRef,
			Message:    fmt.Sprintf("origin function %q not found in %s", cf.OriginFunc, cf.OriginPath),
		}
	}

	originNorm := astnorm.NormalizeFunc(originDecl, originStmt.Redirs, astnorm.ModeStrict)
	copyNorm := astnorm.NormalizeFunc(cf.Func, cf.Stmt.Redirs, astnorm.ModeStrict)
	if originNorm.Hash == copyNorm.Hash {
		return nil
	}

	originFmt := formatFuncBodyNoComments(originDecl, originStmt.Redirs, variant)
	copyFmt := formatFuncBodyNoComments(cf.Func, cf.Stmt.Redirs, variant)
	diffText := UnifiedDiff(
		fmt.Sprintf("%s#%s (origin)", cf.OriginPath, cf.OriginFunc),
		fmt.Sprintf("%s#%s (copy)", pf.Path, copyFuncName),
		originFmt,
		copyFmt,
		3,
	)

	return &Issue{
		File:       pf.Path,
		Line:       cf.Line,
		FuncName:   copyFuncName,
		OriginRef:  cf.OriginRaw,
		OriginPath: originFile.Path,
		Status:     StatusDrift,
		Message:    fmt.Sprintf("function %q has drifted from origin %s", copyFuncName, cf.OriginRaw),
		Diff:       diffText,
	}
}

func resolveOriginPath(fileAbsPath, originPath, cwd string, repoRootCache map[string]string) string {
	if strings.HasPrefix(originPath, "/") {
		dir := filepath.Dir(fileAbsPath)
		root, ok := repoRootCache[dir]
		if !ok {
			root = findRepoRoot(dir, cwd)
			repoRootCache[dir] = root
		}
		trimmed := strings.TrimPrefix(originPath, "/")
		return filepath.Clean(filepath.Join(root, filepath.FromSlash(trimmed)))
	}
	baseDir := filepath.Dir(fileAbsPath)
	return filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(originPath)))
}

func findRepoRoot(startDir, fallbackCWD string) string {
	dir := filepath.Clean(startDir)
	for {
		gitPath := filepath.Join(dir, ".git")
		if _, err := os.Stat(gitPath); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	if fallbackCWD != "" {
		return fallbackCWD
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return startDir
}

func formatFuncBodyNoComments(decl *syntax.FuncDecl, redirs []*syntax.Redirect, variant syntax.LangVariant) string {
	if decl == nil || decl.Body == nil {
		return ""
	}
	wrapper := &syntax.Stmt{
		Cmd:    decl.Body.Cmd,
		Redirs: append(append([]*syntax.Redirect(nil), decl.Body.Redirs...), redirs...),
	}
	var rawBuf bytes.Buffer
	pr := syntax.NewPrinter(syntax.Indent(2))
	if err := pr.Print(&rawBuf, wrapper); err != nil {
		return ""
	}

	// Re-parse with KeepComments(false) to strip all comments cleanly without mutating the original AST.
	p := syntax.NewParser(syntax.KeepComments(false), syntax.Variant(variant))
	reAst, err := p.Parse(bytes.NewReader(rawBuf.Bytes()), "func_body.sh")
	if err != nil {
		return strings.TrimRight(rawBuf.String(), "\n")
	}
	var cleanBuf bytes.Buffer
	if err := pr.Print(&cleanBuf, reAst); err != nil {
		return strings.TrimRight(rawBuf.String(), "\n")
	}
	return strings.TrimRight(cleanBuf.String(), "\n")
}
