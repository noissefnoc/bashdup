package astnorm

import (
	"testing"

	"github.com/noissefnoc/bashdup/internal/parser"
	"mvdan.cc/sh/v3/syntax"
)

func mustParseFunc(t *testing.T, src, funcName string) (*syntax.Stmt, *syntax.FuncDecl) {
	t.Helper()
	pf, err := parser.ParseBytes("test.sh", "/tmp/test.sh", []byte(src), syntax.LangBash)
	if err != nil {
		t.Fatalf("ParseBytes failed: %v", err)
	}
	st, fn := parser.FindFunc(pf, funcName)
	if st == nil || fn == nil {
		t.Fatalf("function %q not found", funcName)
	}
	return st, fn
}

func TestStrictFuncIgnoresCommentsFormattingAndKeyword(t *testing.T) {
	src1 := `foo() {
  # a comment
  local x="$1"
  if [[ -n "$x" ]]; then
    printf '[INFO] %s\n' "$x" >&2
  fi
}
`
	src2 := `function bar {
    local x="$1"; if [[ -n "$x" ]]; then printf '[INFO] %s\n' "$x" >&2; fi
}
`
	st1, fn1 := mustParseFunc(t, src1, "foo")
	st2, fn2 := mustParseFunc(t, src2, "bar")

	r1 := NormalizeFunc(fn1, st1.Redirs, ModeStrict)
	r2 := NormalizeFunc(fn2, st2.Redirs, ModeStrict)

	if r1.Hash != r2.Hash {
		t.Fatalf("strict hashes should match:\n1: %s\n2: %s", r1.Canonical, r2.Canonical)
	}
	if r1.StmtCount < 3 {
		t.Errorf("expected recursive StmtCount >= 3, got %d", r1.StmtCount)
	}
	if r1.NodeCount < 20 {
		t.Errorf("expected NodeCount >= 20, got %d", r1.NodeCount)
	}
}

func TestStrictDetectsVariableAndLiteralDiffs(t *testing.T) {
	src1 := `a() {
  local msg="$1"
  printf '[INFO] %s\n' "$msg" >&2
}
`
	src2 := `b() {
  local text="$1"
  printf '[INFO] %s\n' "$text" >&2
}
`
	st1, fn1 := mustParseFunc(t, src1, "a")
	st2, fn2 := mustParseFunc(t, src2, "b")

	if NormalizeFunc(fn1, st1.Redirs, ModeStrict).Hash == NormalizeFunc(fn2, st2.Redirs, ModeStrict).Hash {
		t.Fatalf("strict mode should distinguish renamed variables")
	}
	if NormalizeFunc(fn1, st1.Redirs, ModeNormalized).Hash != NormalizeFunc(fn2, st2.Redirs, ModeNormalized).Hash {
		t.Fatalf("normalized mode should match renamed variables")
	}
}

func TestNormalizedPreservesCommandsFlagsAndSpecialVars(t *testing.T) {
	srcA := `a() {
  local target="$1"
  rm -rf "$target"
}
`
	srcB := `b() {
  local dest="$1"
  mkdir -p "$dest"
}
`
	srcC := `c() {
  local dest="$1"
  rm -i "$dest"
}
`
	srcD := `d() {
  local dest="$2"
  rm -rf "$dest"
}
`
	stA, fnA := mustParseFunc(t, srcA, "a")
	stB, fnB := mustParseFunc(t, srcB, "b")
	stC, fnC := mustParseFunc(t, srcC, "c")
	stD, fnD := mustParseFunc(t, srcD, "d")

	hA := NormalizeFunc(fnA, stA.Redirs, ModeNormalized).Hash
	hB := NormalizeFunc(fnB, stB.Redirs, ModeNormalized).Hash
	hC := NormalizeFunc(fnC, stC.Redirs, ModeNormalized).Hash
	hD := NormalizeFunc(fnD, stD.Redirs, ModeNormalized).Hash

	if hA == hB {
		t.Errorf("different commands (rm vs mkdir) must NOT match in normalized mode")
	}
	if hA == hC {
		t.Errorf("different flags (-rf vs -i) must NOT match in normalized mode")
	}
	if hA == hD {
		t.Errorf("different positional special vars ($1 vs $2) must NOT match in normalized mode")
	}
}

func TestNormalizedMatchesFlagKeyValueAndArithmetic(t *testing.T) {
	src1 := `f1() {
  local count=0
  curl --output=foo.json "$url"
  (( count++ ))
}
`
	src2 := `f2() {
  local total=1
  curl --output=bar.json "$endpoint"
  (( total++ ))
}
`
	st1, fn1 := mustParseFunc(t, src1, "f1")
	st2, fn2 := mustParseFunc(t, src2, "f2")

	r1 := NormalizeFunc(fn1, st1.Redirs, ModeNormalized)
	r2 := NormalizeFunc(fn2, st2.Redirs, ModeNormalized)
	if r1.Hash != r2.Hash {
		t.Fatalf("expected normalized match:\n1: %s\n2: %s", r1.Canonical, r2.Canonical)
	}
}
