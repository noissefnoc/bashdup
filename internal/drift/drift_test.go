package drift

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noissefnoc/bashdup/internal/directive"
	"github.com/noissefnoc/bashdup/internal/parser"
	"mvdan.cc/sh/v3/syntax"
)

func TestDriftCheckSyncedDriftedBrokenAndRootRelative(t *testing.T) {
	repo := t.TempDir()
	// Simulate a git repository root.
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	write := func(rel, content string) string {
		t.Helper()
		full := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return full
	}

	// Origin file is NOT in the scanned entries to also verify on-demand loading.
	write("lib/logging.sh", `#!/usr/bin/env bash
log_info() {
  # origin comment
  printf '[INFO] %s\n' "$1" >&2
}

log_warn() {
  printf '[WARN] %s\n' "$1" >&2
}
`)

	distPath := write("scripts/dist/run.sh", `#!/usr/bin/env bash
# Synced with different indentation, comment, and function name (relative path)
# bashdup:copied-from ../../lib/logging.sh#log_info reason="standalone"
function _dist_log_info {
    # extra copy comment
    printf '[INFO] %s\n' "$1" >&2
}

# Drifted from origin (repo-root path with leading '/')
# bashdup:copied-from /lib/logging.sh#log_warn reason="standalone"
log_warn() {
  printf '[WARNING] %s\n' "$1" >&2
}

# Broken function reference
# bashdup:copied-from /lib/logging.sh#missing_fn
missing_fn() {
  echo nope
}

# Broken file reference
# bashdup:copied-from ../nonexistent.sh#foo
foo() {
  echo nope
}
`)

	store := parser.NewFileStore(syntax.LangBash)
	pf, err := store.Load(distPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	fd := directive.Parse(pf.Path, pf.AST, directive.Options{})
	if len(fd.Diagnostics) != 0 {
		t.Fatalf("unexpected directive diagnostics: %+v", fd.Diagnostics)
	}

	issues := Check([]FileEntry{{File: pf, Directives: fd}}, store, syntax.LangBash, repo)
	if len(issues) != 3 {
		t.Fatalf("expected 3 issues (1 drift + 2 broken), got %d: %+v", len(issues), issues)
	}

	if issues[0].Status != StatusDrift || issues[0].FuncName != "log_warn" {
		t.Errorf("issue[0] expected drift for log_warn, got %+v", issues[0])
	}
	if !strings.Contains(issues[0].Diff, "-[WARN]") && !strings.Contains(issues[0].Diff, "[WARN]") {
		t.Errorf("expected unified diff showing WARN vs WARNING, got:\n%s", issues[0].Diff)
	}
	if !strings.Contains(issues[0].Diff, "[WARNING]") {
		t.Errorf("expected unified diff to include [WARNING], got:\n%s", issues[0].Diff)
	}
	if issues[1].Status != StatusBrokenRef || !strings.Contains(issues[1].Message, "missing_fn") {
		t.Errorf("issue[1] expected broken ref for missing_fn, got %+v", issues[1])
	}
	if issues[2].Status != StatusBrokenRef || !strings.Contains(issues[2].Message, "nonexistent.sh") {
		t.Errorf("issue[2] expected broken ref for nonexistent.sh, got %+v", issues[2])
	}
}
