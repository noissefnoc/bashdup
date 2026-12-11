package parser

import (
	"os"
	"path/filepath"
	"testing"

	"mvdan.cc/sh/v3/syntax"
)

func TestParseBytesEffectiveLinesAndComments(t *testing.T) {
	src := `#!/usr/bin/env bash
# top comment

foo() {
  echo "hello # not a comment" # trailing comment
  cat <<'EOF'
# inside heredoc
EOF
}
`
	pf, err := ParseBytes("test.sh", "/tmp/test.sh", []byte(src), syntax.LangBash)
	if err != nil {
		t.Fatalf("ParseBytes failed: %v", err)
	}

	// Lines:
	// 1: #!/usr/bin/env bash (comment-only)
	// 2: # top comment (comment-only)
	// 3: blank
	// 4: foo() { (effective)
	// 5: echo ... # trailing (effective)
	// 6: cat <<'EOF' (effective)
	// 7: # inside heredoc (effective - not a syntax.Comment)
	// 8: EOF (effective)
	// 9: } (effective)
	wantEffective := []int{4, 5, 6, 7, 8, 9}
	if len(pf.EffectiveLines) != len(wantEffective) {
		t.Fatalf("EffectiveLines = %v, want %v", pf.EffectiveLines, wantEffective)
	}
	for _, ln := range wantEffective {
		if !pf.EffectiveLines[ln] {
			t.Errorf("expected line %d to be effective", ln)
		}
	}

	stmt, decl := FindFunc(pf, "foo")
	if stmt == nil || decl == nil {
		t.Fatalf("FindFunc(foo) returned nil")
	}
	if decl.Name.Value != "foo" {
		t.Fatalf("got func %q, want foo", decl.Name.Value)
	}
}

func TestFileStoreCachingAndParseError(t *testing.T) {
	dir := t.TempDir()
	goodPath := filepath.Join(dir, "good.sh")
	badPath := filepath.Join(dir, "bad.sh")

	if err := os.WriteFile(goodPath, []byte("echo ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badPath, []byte("if then fi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	store := NewFileStore(syntax.LangBash)
	pf1, err := store.Load(goodPath)
	if err != nil {
		t.Fatalf("Load goodPath failed: %v", err)
	}
	pf2, err := store.Load(goodPath)
	if err != nil {
		t.Fatalf("Load cached goodPath failed: %v", err)
	}
	if pf1 != pf2 {
		t.Fatalf("expected cached pointer to match")
	}

	if _, err := store.Load(badPath); err == nil {
		t.Fatalf("expected parse error for bad.sh, got nil")
	}
}
