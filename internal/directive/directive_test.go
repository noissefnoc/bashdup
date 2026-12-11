package directive

import (
	"testing"

	"github.com/noissefnoc/bashdup/internal/parser"
	"mvdan.cc/sh/v3/syntax"
)

func TestParseDirectivesBasicAndHeredocSafety(t *testing.T) {
	src := `#!/usr/bin/env bash
# bashdup:ignore reason="standalone helper"
log_info() {
  echo "info"
}

# bashdup:ignore-start reason="boilerplate"
set -euo pipefail
IFS=$'\n\t'
# bashdup:ignore-end

keep_me() {
  cat <<'EOF'
# bashdup:ignore-file
# bashdup:unknown-inside-heredoc
EOF
  echo "# bashdup:ignore inside string"
}

# bashdup:copied-from ../lib/logging.sh#log_err reason="single-file dist"
log_err() {
  printf '[ERR] %s\n' "$1" >&2
}
`
	pf, err := parser.ParseBytes("script.sh", "/tmp/script.sh", []byte(src), syntax.LangBash)
	if err != nil {
		t.Fatalf("ParseBytes failed: %v", err)
	}

	fd := Parse(pf.Path, pf.AST, Options{RequireReason: true})
	if len(fd.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", fd.Diagnostics)
	}
	if fd.IgnoreFile {
		t.Fatalf("heredoc # bashdup:ignore-file should NOT trigger IgnoreFile")
	}
	if len(fd.IgnoreRanges) != 1 {
		t.Fatalf("got %d ignore ranges, want 1", len(fd.IgnoreRanges))
	}
	// 1 ignore + 1 ignore-start = 2 (copied-from must not increment IgnoreCount).
	if fd.IgnoreCount != 2 {
		t.Fatalf("got IgnoreCount=%d, want 2", fd.IgnoreCount)
	}
	if len(fd.CopiedFroms) != 1 {
		t.Fatalf("got %d copied-from refs, want 1", len(fd.CopiedFroms))
	}
	cf := fd.CopiedFroms[0]
	if cf.OriginPath != "../lib/logging.sh" || cf.OriginFunc != "log_err" || cf.Reason != "single-file dist" {
		t.Fatalf("unexpected copied-from ref: %+v", cf)
	}

	logInfoStmt, _ := parser.FindFunc(pf, "log_info")
	keepMeStmt, _ := parser.FindFunc(pf, "keep_me")
	logErrStmt, _ := parser.FindFunc(pf, "log_err")

	if !fd.IsStmtIgnored(logInfoStmt) {
		t.Errorf("expected log_info to be ignored")
	}
	if fd.IsStmtIgnored(keepMeStmt) {
		t.Errorf("expected keep_me NOT to be ignored")
	}
	if !fd.IsStmtIgnored(logErrStmt) {
		t.Errorf("expected copied-from log_err to be excluded from normal clone detection")
	}
}

func TestIgnoreEndAtBlockAndFileLast(t *testing.T) {
	src := `foo() {
  # bashdup:ignore-start reason="end of block"
  echo a
  echo b
  # bashdup:ignore-end
}

# bashdup:ignore-start reason="end of file"
echo tail
# bashdup:ignore-end
`
	pf, err := parser.ParseBytes("tail.sh", "/tmp/tail.sh", []byte(src), syntax.LangBash)
	if err != nil {
		t.Fatalf("ParseBytes failed: %v", err)
	}
	fd := Parse(pf.Path, pf.AST, Options{RequireReason: true})
	if len(fd.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", fd.Diagnostics)
	}
	if len(fd.IgnoreRanges) != 2 {
		t.Fatalf("got %d ignore ranges, want 2", len(fd.IgnoreRanges))
	}
}

func TestDirectiveDiagnostics(t *testing.T) {
	src := `# bashdup:ignore
echo missing_reason

# bashdup:ignroe reason="typo"
echo typo

# bashdup:ignore-end

# bashdup:copied-from ../lib/a.sh#foo
echo not_a_func

# bashdup:ignore-start reason="unclosed"
echo tail
`
	pf, err := parser.ParseBytes("diag.sh", "/tmp/diag.sh", []byte(src), syntax.LangBash)
	if err != nil {
		t.Fatalf("ParseBytes failed: %v", err)
	}
	fd := Parse(pf.Path, pf.AST, Options{RequireReason: true})

	gotKinds := make(map[DiagnosticKind]int)
	for _, d := range fd.Diagnostics {
		gotKinds[d.Kind]++
	}
	wantKinds := []DiagnosticKind{
		DiagMissingReason,
		DiagUnknownDirective,
		DiagUnmatchedEnd,
		DiagCopiedFromNotFunc,
		DiagUnclosedRange,
	}
	for _, k := range wantKinds {
		if gotKinds[k] == 0 {
			t.Errorf("expected diagnostic kind %q, got diagnostics: %+v", k, fd.Diagnostics)
		}
	}
}

func TestCopiedFromDoesNotRequireReason(t *testing.T) {
	src := `# bashdup:copied-from ../lib/common.sh#helper
helper() {
  echo ok
}
`
	pf, err := parser.ParseBytes("cf.sh", "/tmp/cf.sh", []byte(src), syntax.LangBash)
	if err != nil {
		t.Fatalf("ParseBytes failed: %v", err)
	}
	fd := Parse(pf.Path, pf.AST, Options{RequireReason: true})
	if len(fd.Diagnostics) != 0 {
		t.Fatalf("copied-from without reason should not fail --require-reason: %+v", fd.Diagnostics)
	}
}
