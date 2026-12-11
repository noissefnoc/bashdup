package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noissefnoc/bashdup/internal/report"
)

func testdataPath(t *testing.T, parts ...string) string {
	t.Helper()
	elems := append([]string{"..", "..", "testdata"}, parts...)
	return filepath.Join(elems...)
}

func TestIntegrationTestdataFixtures(t *testing.T) {
	t.Run("exact clones detected with nested merge", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := Run(context.Background(), []string{testdataPath(t, "exact"), "--format", "json"}, nil, &out, &errOut)
		if code != 1 {
			t.Fatalf("expected exit 1, got %d\nstdout=%s\nstderr=%s", code, out.String(), errOut.String())
		}
		var res report.Result
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal json: %v", err)
		}
		// Expect 2 clone groups: deploy_service/publish_service func + while/case block.
		if res.Summary.CloneGroups != 2 {
			t.Fatalf("expected 2 clone groups (func + while/case), got %d: %+v", res.Summary.CloneGroups, res.Clones)
		}
	})

	t.Run("normalized mode detects renamed clones without false positives", func(t *testing.T) {
		var out, errOut bytes.Buffer
		strictCode := Run(context.Background(), []string{"--mode", "strict", testdataPath(t, "normalized")}, nil, &out, &errOut)
		if strictCode != 0 {
			t.Fatalf("strict mode expected exit 0, got %d\nstdout=%s", strictCode, out.String())
		}

		out.Reset()
		errOut.Reset()
		normCode := Run(context.Background(), []string{"--mode", "normalized", "--format", "json", testdataPath(t, "normalized")}, nil, &out, &errOut)
		if normCode != 1 {
			t.Fatalf("normalized mode expected exit 1, got %d\nstdout=%s", normCode, out.String())
		}
		var res report.Result
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal json: %v", err)
		}
		// Only download_users/download_orders should match; cleanup_cache (rm -rf) vs prepare_workdir (mkdir -p) must NOT match.
		if res.Summary.CloneGroups != 1 {
			t.Fatalf("expected exactly 1 normalized clone group, got %d: %+v", res.Summary.CloneGroups, res.Clones)
		}
		if res.Clones[0].Kind != "func" {
			t.Fatalf("expected KindFunc for normalized function clone, got %q", res.Clones[0].Kind)
		}
		if res.Clones[0].Occurrences[0].FuncName != "download_users" || res.Clones[0].Occurrences[1].FuncName != "download_orders" {
			t.Fatalf("unexpected normalized func names: %+v", res.Clones[0].Occurrences)
		}
	})

	t.Run("directives suppress clones and require-reason enforces reasons", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := Run(context.Background(), []string{
			"--require-reason",
			"--format", "json",
			testdataPath(t, "directives", "valid_a.sh"),
			testdataPath(t, "directives", "valid_b.sh"),
		}, nil, &out, &errOut)
		if code != 0 {
			t.Fatalf("expected exit 0 for valid directives, got %d\nstdout=%s\nstderr=%s", code, out.String(), errOut.String())
		}
		var validRes report.Result
		if err := json.Unmarshal(out.Bytes(), &validRes); err != nil {
			t.Fatalf("unmarshal valid directives json: %v", err)
		}
		if !validRes.Passed || validRes.Summary.IgnoredCount != 2 {
			t.Fatalf("expected passed=true and ignored_count=2, got passed=%v summary=%+v", validRes.Passed, validRes.Summary)
		}

		out.Reset()
		errOut.Reset()
		code = Run(context.Background(), []string{
			"--require-reason",
			"--format", "json",
			testdataPath(t, "directives", "missing_reason"),
		}, nil, &out, &errOut)
		if code != 1 {
			t.Fatalf("expected exit 1 for missing reason, got %d\nstdout=%s", code, out.String())
		}
		var diagRes report.Result
		if err := json.Unmarshal(out.Bytes(), &diagRes); err != nil {
			t.Fatalf("unmarshal diag json: %v", err)
		}
		if diagRes.Passed || len(diagRes.FailureReasons) != 1 || diagRes.FailureReasons[0] != report.FailureDirectiveViolation {
			t.Fatalf("expected directive_violation, got passed=%v reasons=%v", diagRes.Passed, diagRes.FailureReasons)
		}
		if diagRes.Summary.IgnoredCount != 1 {
			t.Fatalf("expected ignored_count=1, got %d", diagRes.Summary.IgnoredCount)
		}
	})

	t.Run("copied-from synced passes and drifted fails with diff", func(t *testing.T) {
		var out, errOut bytes.Buffer
		// Scan only synced/ (lib/ is loaded on-demand!)
		code := Run(context.Background(), []string{"--format", "json", testdataPath(t, "drift", "synced")}, nil, &out, &errOut)
		if code != 0 {
			t.Fatalf("expected exit 0 for synced copied-from, got %d\nstdout=%s\nstderr=%s", code, out.String(), errOut.String())
		}
		var syncedRes report.Result
		if err := json.Unmarshal(out.Bytes(), &syncedRes); err != nil {
			t.Fatalf("unmarshal synced json: %v", err)
		}
		if !syncedRes.Passed || syncedRes.Summary.CopiedFromCount != 1 || syncedRes.Summary.IgnoredCount != 0 {
			t.Fatalf("unexpected synced summary: passed=%v summary=%+v", syncedRes.Passed, syncedRes.Summary)
		}

		out.Reset()
		errOut.Reset()
		code = Run(context.Background(), []string{testdataPath(t, "drift", "drifted")}, nil, &out, &errOut)
		if code != 1 {
			t.Fatalf("expected exit 1 for drifted copied-from, got %d\nstdout=%s", code, out.String())
		}
		if !strings.Contains(out.String(), "[DRIFT]") || !strings.Contains(out.String(), "[WARNING]") {
			t.Errorf("expected DRIFT diff output, got:\n%s", out.String())
		}
	})

	t.Run("parse error returns exit code 2", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := Run(context.Background(), []string{testdataPath(t, "parse_error")}, nil, &out, &errOut)
		if code != 2 {
			t.Fatalf("expected exit 2 for parse error, got %d\nstdout=%s\nstderr=%s", code, out.String(), errOut.String())
		}
	})
}
