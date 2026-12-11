package detector

import (
	"testing"

	"github.com/noissefnoc/bashdup/internal/astnorm"
	"github.com/noissefnoc/bashdup/internal/directive"
	"github.com/noissefnoc/bashdup/internal/parser"
	"mvdan.cc/sh/v3/syntax"
)

func makeInput(t *testing.T, name, src string) FileInput {
	t.Helper()
	pf, err := parser.ParseBytes(name, "/virtual/"+name, []byte(src), syntax.LangBash)
	if err != nil {
		t.Fatalf("ParseBytes(%s): %v", name, err)
	}
	fd := directive.Parse(pf.Path, pf.AST, directive.Options{})
	return FileInput{File: pf, Directives: fd}
}

func TestDetectFuncClonesAndNestedMerge(t *testing.T) {
	srcA := `#!/usr/bin/env bash
deploy_app() {
  local env="$1"
  if [[ -z "$env" ]]; then
    printf '[ERR] missing env\n' >&2
    return 1
  fi
  printf '[INFO] deploying %s\n' "$env"
  mkdir -p "/tmp/${env}"
  cp ./artifact "/tmp/${env}/app"
}
`
	srcB := `#!/usr/bin/env bash
# Different function name & keyword style, identical body
function release_service {
  local env="$1"
  if [[ -z "$env" ]]; then
    printf '[ERR] missing env\n' >&2
    return 1
  fi
  printf '[INFO] deploying %s\n' "$env"
  mkdir -p "/tmp/${env}"
  cp ./artifact "/tmp/${env}/app"
}
`
	rep := Detect([]FileInput{
		makeInput(t, "a.sh", srcA),
		makeInput(t, "b.sh", srcB),
	}, Options{
		Mode:     astnorm.ModeStrict,
		MinStmts: 3,
		MinNodes: 20,
		MinLines: 5,
	})

	if len(rep.Clones) != 1 {
		t.Fatalf("expected 1 merged func clone, got %d: %+v", len(rep.Clones), rep.Clones)
	}
	c := rep.Clones[0]
	if c.Kind != KindFunc {
		t.Errorf("expected KindFunc, got %q", c.Kind)
	}
	if len(c.Occurrences) != 2 {
		t.Fatalf("expected 2 occurrences, got %d", len(c.Occurrences))
	}
	if c.Occurrences[0].FuncName != "deploy_app" || c.Occurrences[1].FuncName != "release_service" {
		t.Errorf("unexpected func names: %+v", c.Occurrences)
	}
	if rep.DuplicationPercent <= 90.0 || rep.DuplicationPercent > 100.0 {
		t.Errorf("unexpected duplication percent: %.2f", rep.DuplicationPercent)
	}
}

func TestDetectSingleCompoundArgParseWhileCase(t *testing.T) {
	argParse := `#!/usr/bin/env bash
while [[ $# -gt 0 ]]; do
  case "$1" in
    -v|--verbose)
      VERBOSE=1
      shift
      ;;
    -o|--output)
      OUTPUT="$2"
      shift 2
      ;;
    *)
      printf 'unknown option: %s\n' "$1" >&2
      exit 1
      ;;
  esac
done
`
	rep := Detect([]FileInput{
		makeInput(t, "cli1.sh", argParse),
		makeInput(t, "cli2.sh", argParse),
	}, Options{
		Mode:     astnorm.ModeStrict,
		MinStmts: 3,
		MinNodes: 20,
		MinLines: 5,
	})

	if len(rep.Clones) != 1 {
		t.Fatalf("expected single compound while/case clone to be detected, got %d: %+v", len(rep.Clones), rep.Clones)
	}
	if rep.Clones[0].Kind != KindBlock {
		t.Errorf("expected KindBlock, got %q", rep.Clones[0].Kind)
	}
}

func TestDetectNormalizedModeVsStrictMode(t *testing.T) {
	src1 := `#!/usr/bin/env bash
fetch_users() {
  local api_url="$1"
  local out_file="$2"
  if [[ -z "$api_url" ]]; then
    printf '[ERR] url required\n' >&2
    return 1
  fi
  curl -fsSL "$api_url" -o "$out_file"
  printf 'saved users to %s\n' "$out_file"
}
`
	src2 := `#!/usr/bin/env bash
fetch_orders() {
  local endpoint="$1"
  local dest_path="$2"
  if [[ -z "$endpoint" ]]; then
    printf '[ERR] endpoint required\n' >&2
    return 1
  fi
  curl -fsSL "$endpoint" -o "$dest_path"
  printf 'saved orders to %s\n' "$dest_path"
}
`
	inputs := []FileInput{
		makeInput(t, "users.sh", src1),
		makeInput(t, "orders.sh", src2),
	}

	strictRep := Detect(inputs, Options{
		Mode:     astnorm.ModeStrict,
		MinStmts: 3,
		MinNodes: 20,
		MinLines: 5,
	})
	if len(strictRep.Clones) != 0 {
		t.Fatalf("strict mode should find 0 clones, got %d", len(strictRep.Clones))
	}

	normRep := Detect(inputs, Options{
		Mode:     astnorm.ModeNormalized,
		MinStmts: 3,
		MinNodes: 20,
		MinLines: 5,
	})
	if len(normRep.Clones) != 1 {
		t.Fatalf("normalized mode should find 1 clone, got %d: %+v", len(normRep.Clones), normRep.Clones)
	}
	if normRep.Clones[0].Kind != KindFunc {
		t.Fatalf("expected normalized function clone to have KindFunc, got %q", normRep.Clones[0].Kind)
	}
	if normRep.Clones[0].Occurrences[0].FuncName != "fetch_orders" || normRep.Clones[0].Occurrences[1].FuncName != "fetch_users" {
		t.Fatalf("unexpected normalized func names: %+v", normRep.Clones[0].Occurrences)
	}
}

func TestDetectRespectsIgnoreAndCopiedFrom(t *testing.T) {
	src1 := `#!/usr/bin/env bash
log_info() {
  local msg="$1"
  if [[ -n "$msg" ]]; then
    printf '[INFO] %s\n' "$msg" >&2
  fi
  return 0
}
`
	src2 := `#!/usr/bin/env bash
# bashdup:copied-from ./lib.sh#log_info reason="single-file dist"
log_info() {
  local msg="$1"
  if [[ -n "$msg" ]]; then
    printf '[INFO] %s\n' "$msg" >&2
  fi
  return 0
}
`
	rep := Detect([]FileInput{
		makeInput(t, "lib.sh", src1),
		makeInput(t, "dist.sh", src2),
	}, Options{
		Mode:     astnorm.ModeStrict,
		MinStmts: 3,
		MinNodes: 15,
		MinLines: 5,
	})
	if len(rep.Clones) != 0 {
		t.Fatalf("copied-from function should be excluded from clone report, got %+v", rep.Clones)
	}
}
