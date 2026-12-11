package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noissefnoc/bashdup/internal/report"
)

func TestRunVersionAndHelp(t *testing.T) {
	var out, errOut bytes.Buffer
	code := Run(context.Background(), []string{"--version"}, nil, &out, &errOut)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%s)", code, errOut.String())
	}
	if !strings.HasPrefix(out.String(), "bashdup ") {
		t.Fatalf("unexpected version output: %q", out.String())
	}

	out.Reset()
	errOut.Reset()
	code = Run(context.Background(), []string{"--help"}, nil, &out, &errOut)
	if code != 0 {
		t.Fatalf("expected exit 0 for --help, got %d", code)
	}
	helpText := errOut.String()
	for _, want := range []string{"Directives", "# bashdup:ignore", "# bashdup:copied-from", "Exit codes:"} {
		if !strings.Contains(helpText, want) {
			t.Errorf("--help missing %q:\n%s", want, helpText)
		}
	}
}

func TestRunEndToEndFlagsThresholdDriftAndParseError(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, content string) string {
		t.Helper()
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return full
	}

	write("exact/a.sh", `#!/usr/bin/env bash
deploy() {
  local env="$1"
  if [[ -z "$env" ]]; then
    printf '[ERR] missing env\n' >&2
    return 1
  fi
  printf '[INFO] deploying %s\n' "$env"
}
`)
	write("exact/b.sh", `#!/usr/bin/env bash
function deploy_copy {
  local env="$1"
  if [[ -z "$env" ]]; then
    printf '[ERR] missing env\n' >&2
    return 1
  fi
  printf '[INFO] deploying %s\n' "$env"
}
`)

	// Trailing flags + JSON output
	var out, errOut bytes.Buffer
	code := Run(context.Background(), []string{filepath.Join(dir, "exact"), "--format", "json", "--mode", "strict"}, nil, &out, &errOut)
	if code != 1 {
		t.Fatalf("expected exit 1 for exact clone, got %d\nstdout=%s\nstderr=%s", code, out.String(), errOut.String())
	}
	var res report.Result
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	if res.Summary.CloneGroups != 1 {
		t.Fatalf("expected 1 clone group, got %+v", res.Summary)
	}
	if res.Passed {
		t.Fatalf("expected passed=false when clones exceed threshold")
	}
	if len(res.FailureReasons) != 1 || res.FailureReasons[0] != report.FailureThresholdExceeded {
		t.Fatalf("unexpected failure_reasons: %v", res.FailureReasons)
	}

	// Threshold 100% passes when only clones exist
	out.Reset()
	errOut.Reset()
	code = Run(context.Background(), []string{"--threshold", "100", "--format", "json", filepath.Join(dir, "exact")}, nil, &out, &errOut)
	if code != 0 {
		t.Fatalf("expected exit 0 with --threshold 100, got %d\nstdout=%s", code, out.String())
	}
	var passRes report.Result
	if err := json.Unmarshal(out.Bytes(), &passRes); err != nil {
		t.Fatalf("invalid json on pass: %v", err)
	}
	if !passRes.Passed || len(passRes.FailureReasons) != 0 {
		t.Fatalf("expected passed=true and empty failure_reasons, got passed=%v reasons=%v", passRes.Passed, passRes.FailureReasons)
	}

	// Parse error yields exit code 2 even while continuing other files
	write("broken/bad.sh", "if then fi\n")
	write("broken/good.sh", "echo ok\n")
	out.Reset()
	errOut.Reset()
	code = Run(context.Background(), []string{filepath.Join(dir, "broken"), "--format", "json"}, nil, &out, &errOut)
	if code != 2 {
		t.Fatalf("expected exit 2 for parse error, got %d\nstdout=%s\nstderr=%s", code, out.String(), errOut.String())
	}
	var brokenRes report.Result
	if err := json.Unmarshal(out.Bytes(), &brokenRes); err != nil {
		t.Fatalf("invalid json on parse error: %v", err)
	}
	if brokenRes.Summary.ParseErrorCount != 1 || brokenRes.Summary.FilesScanned != 1 {
		t.Fatalf("expected 1 parse error and 1 scanned file, got %+v", brokenRes.Summary)
	}
	if brokenRes.Passed || len(brokenRes.FailureReasons) != 1 || brokenRes.FailureReasons[0] != report.FailureParseError {
		t.Fatalf("expected passed=false with parse_error, got passed=%v reasons=%v", brokenRes.Passed, brokenRes.FailureReasons)
	}
}
