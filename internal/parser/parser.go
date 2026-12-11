// Package parser wraps mvdan.cc/sh/v3/syntax with file caching and effective-line computation.
package parser

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// ParsedFile holds a parsed shell script and derived line metadata.
type ParsedFile struct {
	Path           string
	AbsPath        string
	Source         []byte
	Lines          []string
	EffectiveLines map[int]bool // 1-based line numbers containing non-blank, non-comment-only code
	AST            *syntax.File
}

// ParseVariant converts a CLI variant name to syntax.LangVariant.
func ParseVariant(name string) (syntax.LangVariant, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "bash":
		return syntax.LangBash, nil
	case "posix", "sh":
		return syntax.LangPOSIX, nil
	case "mksh":
		return syntax.LangMirBSDKorn, nil
	case "bats":
		return syntax.LangBats, nil
	default:
		return 0, fmt.Errorf("unsupported shell variant %q (supported: bash, posix, mksh, bats)", name)
	}
}

// FileStore parses shell scripts and caches them by absolute path.
type FileStore struct {
	variant syntax.LangVariant
	cache   map[string]*ParsedFile
}

// NewFileStore creates a new FileStore using the given language variant.
func NewFileStore(variant syntax.LangVariant) *FileStore {
	return &FileStore{
		variant: variant,
		cache:   make(map[string]*ParsedFile),
	}
}

// Load reads, parses, and caches the shell script at path.
func (s *FileStore) Load(path string) (*ParsedFile, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve path %s: %w", path, err)
	}
	abs = filepath.Clean(abs)
	if pf, ok := s.cache[abs]; ok {
		return pf, nil
	}

	src, err := os.ReadFile(abs)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	pf, err := ParseBytes(path, abs, src, s.variant)
	if err != nil {
		return nil, err
	}
	s.cache[abs] = pf
	return pf, nil
}

// ParseBytes parses shell source bytes without filesystem I/O.
func ParseBytes(displayPath, absPath string, src []byte, variant syntax.LangVariant) (*ParsedFile, error) {
	p := syntax.NewParser(
		syntax.KeepComments(true),
		syntax.Variant(variant),
	)
	file, err := p.Parse(bytes.NewReader(src), displayPath)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", displayPath, err)
	}

	lines := splitLines(string(src))
	effective := computeEffectiveLines(lines, file)

	return &ParsedFile{
		Path:           displayPath,
		AbsPath:        absPath,
		Source:         src,
		Lines:          lines,
		EffectiveLines: effective,
		AST:            file,
	}, nil
}

// FindFunc locates the last FuncDecl with the given name in the parsed file,
// matching Bash runtime semantics where later definitions override earlier ones.
func FindFunc(pf *ParsedFile, name string) (*syntax.Stmt, *syntax.FuncDecl) {
	var foundStmt *syntax.Stmt
	var foundDecl *syntax.FuncDecl

	syntax.Walk(pf.AST, func(n syntax.Node) bool {
		stmt, ok := n.(*syntax.Stmt)
		if !ok {
			return true
		}
		if decl, ok := stmt.Cmd.(*syntax.FuncDecl); ok {
			if decl.Name != nil && decl.Name.Value == name {
				foundStmt = stmt
				foundDecl = decl
			}
		}
		return true
	})

	return foundStmt, foundDecl
}

func splitLines(src string) []string {
	if src == "" {
		return nil
	}
	raw := strings.Split(src, "\n")
	// Avoid counting an empty trailing entry after a final newline.
	if len(raw) > 0 && raw[len(raw)-1] == "" {
		raw = raw[:len(raw)-1]
	}
	for i := range raw {
		raw[i] = strings.TrimRight(raw[i], "\r")
	}
	return raw
}

func computeEffectiveLines(lines []string, astFile *syntax.File) map[int]bool {
	commentOnly := make(map[int]bool)

	syntax.Walk(astFile, func(n syntax.Node) bool {
		c, ok := n.(*syntax.Comment)
		if !ok {
			return true
		}
		lineNum := int(c.Hash.Line())
		col := int(c.Hash.Col())
		if lineNum < 1 || lineNum > len(lines) {
			return true
		}
		line := lines[lineNum-1]
		// Col is 1-based byte/rune offset of '#'. If everything before '#' is whitespace,
		// this line is comment-only.
		prefixLen := col - 1
		if prefixLen > len(line) {
			prefixLen = len(line)
		}
		if prefixLen < 0 {
			prefixLen = 0
		}
		if strings.TrimSpace(line[:prefixLen]) == "" {
			commentOnly[lineNum] = true
		}
		return true
	})

	effective := make(map[int]bool, len(lines))
	for i, line := range lines {
		lineNum := i + 1
		if strings.TrimSpace(line) == "" {
			continue
		}
		if commentOnly[lineNum] {
			continue
		}
		effective[lineNum] = true
	}
	return effective
}
