package report

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/noissefnoc/bashdup/internal/astnorm"
	"github.com/noissefnoc/bashdup/internal/detector"
	"github.com/noissefnoc/bashdup/internal/directive"
	"github.com/noissefnoc/bashdup/internal/drift"
)

func TestFormatTextAndJSON(t *testing.T) {
	res := Result{
		Mode:      "strict",
		Variant:   "bash",
		Threshold: 0,
		Summary: Summary{
			FilesScanned:       2,
			EffectiveLines:     40,
			DuplicatedLines:    10,
			DuplicationPercent: 25.0,
			CloneGroups:        1,
			DriftCount:         1,
			DiagnosticCount:    1,
		},
		Clones: []detector.Clone{
			{
				ID:        1,
				Kind:      detector.KindFunc,
				Mode:      astnorm.ModeStrict,
				Hash:      "abcdef0123456789",
				LineCount: 5,
				StmtCount: 3,
				NodeCount: 25,
				Occurrences: []detector.Occurrence{
					{File: "a.sh", StartLine: 1, EndLine: 5, FuncName: "foo"},
					{File: "b.sh", StartLine: 10, EndLine: 14, FuncName: "bar"},
				},
			},
		},
		Drifts: []drift.Issue{
			{
				File:      "dist.sh",
				Line:      3,
				FuncName:  "log_warn",
				OriginRef: "../lib/log.sh#log_warn",
				Status:    drift.StatusDrift,
				Message:   "drifted",
				Diff:      "--- origin\n+++ copy\n-old\n+new",
			},
		},
		Diagnostics: []directive.Diagnostic{
			{
				File:    "c.sh",
				Line:    2,
				Kind:    directive.DiagMissingReason,
				Message: "reason required",
			},
		},
	}

	var textBuf bytes.Buffer
	if err := FormatText(&textBuf, res); err != nil {
		t.Fatalf("FormatText failed: %v", err)
	}
	txt := textBuf.String()
	for _, substr := range []string{"Clones (1 groups):", "a.sh:1-5 (func foo)", "[DRIFT] dist.sh:3", "Directive Diagnostics (1):", "25.00%"} {
		if !strings.Contains(txt, substr) {
			t.Errorf("text output missing %q:\n%s", substr, txt)
		}
	}

	var jsonBuf bytes.Buffer
	if err := FormatJSON(&jsonBuf, res); err != nil {
		t.Fatalf("FormatJSON failed: %v", err)
	}
	var decoded Result
	if err := json.Unmarshal(jsonBuf.Bytes(), &decoded); err != nil {
		t.Fatalf("FormatJSON produced invalid JSON: %v\n%s", err, jsonBuf.String())
	}
	if len(decoded.Clones) != 1 || len(decoded.Drifts) != 1 || len(decoded.Diagnostics) != 1 {
		t.Fatalf("unexpected decoded JSON result: %+v", decoded)
	}
	if decoded.ParseErrors == nil {
		t.Errorf("expected ParseErrors to be non-nil empty slice in JSON")
	}
}
