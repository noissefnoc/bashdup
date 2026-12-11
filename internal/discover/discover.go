// Package discover finds shell script files by extension and shebang while honoring exclusions.
package discover

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Options configures file discovery.
type Options struct {
	Variant  string
	Excludes []string
}

var defaultExcludedDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
}

var shellInterpreters = map[string]bool{
	"sh":   true,
	"bash": true,
	"dash": true,
	"ash":  true,
	"ksh":  true,
	"mksh": true,
	"bats": true,
}

// Discover walks the given paths (defaulting to ".") and returns sorted shell script paths.
// Explicitly provided file paths are always included if they exist and are not excluded.
func Discover(roots []string, opts Options) ([]string, error) {
	if len(roots) == 0 {
		roots = []string{"."}
	}

	seen := make(map[string]struct{})
	var files []string

	for _, root := range roots {
		info, err := os.Stat(root)
		if err != nil {
			return nil, fmt.Errorf("stat %s: %w", root, err)
		}

		if !info.IsDir() {
			clean := filepath.Clean(root)
			if matchAnyExclude(clean, clean, opts.Excludes) {
				continue
			}
			abs, err := filepath.Abs(clean)
			if err != nil {
				abs = clean
			}
			if _, ok := seen[abs]; !ok {
				seen[abs] = struct{}{}
				files = append(files, clean)
			}
			continue
		}

		err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}

			clean := filepath.Clean(p)
			rel, relErr := filepath.Rel(root, clean)
			if relErr != nil {
				rel = clean
			}

			if d.IsDir() {
				if p != root {
					if defaultExcludedDirs[d.Name()] || matchAnyExclude(clean, rel, opts.Excludes) {
						return fs.SkipDir
					}
				}
				return nil
			}

			if !d.Type().IsRegular() && d.Type()&fs.ModeSymlink == 0 {
				return nil
			}
			if d.Type()&fs.ModeSymlink != 0 {
				targetInfo, statErr := os.Stat(clean)
				if statErr != nil || !targetInfo.Mode().IsRegular() {
					return nil
				}
			}

			if matchAnyExclude(clean, rel, opts.Excludes) {
				return nil
			}

			ok, err := isShellFile(clean, opts.Variant)
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}

			abs, err := filepath.Abs(clean)
			if err != nil {
				abs = clean
			}
			if _, exists := seen[abs]; !exists {
				seen[abs] = struct{}{}
				files = append(files, clean)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	sort.Strings(files)
	return files, nil
}

func isShellFile(filePath, variant string) (bool, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return false, fmt.Errorf("open %s: %w", filePath, err)
	}
	defer f.Close()

	buf := make([]byte, 512)
	n, err := f.Read(buf)
	if err != nil && err != io.EOF {
		return false, fmt.Errorf("read %s: %w", filePath, err)
	}
	head := buf[:n]

	// Reject binary files containing NUL bytes.
	if bytes.IndexByte(head, 0) >= 0 {
		return false, nil
	}

	// Check shebang on the first line if present.
	if bytes.HasPrefix(head, []byte("#!")) {
		firstLine := head
		if idx := bytes.IndexByte(head, '\n'); idx >= 0 {
			firstLine = head[:idx]
		}
		interp := parseShebangInterpreter(string(firstLine))
		return shellInterpreters[interp], nil
	}

	return hasShellExtension(filePath, variant), nil
}

func hasShellExtension(filePath, variant string) bool {
	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".sh", ".bash":
		return true
	case ".bats":
		return variant == "bats"
	case ".mksh", ".ksh":
		return variant == "mksh"
	default:
		return false
	}
}

func parseShebangInterpreter(line string) string {
	line = strings.TrimSpace(strings.TrimPrefix(line, "#!"))
	line = strings.TrimRight(line, "\r")
	if line == "" {
		return ""
	}
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return ""
	}
	cmd := path.Base(fields[0])
	if cmd != "env" {
		return cmd
	}
	// Handle `#!/usr/bin/env [-S] [VAR=VAL ...] <interpreter> [args...]`
	for _, tok := range fields[1:] {
		if strings.HasPrefix(tok, "-") {
			continue
		}
		if strings.Contains(tok, "=") {
			continue
		}
		return path.Base(tok)
	}
	return ""
}

func matchAnyExclude(fullPath, relPath string, patterns []string) bool {
	if len(patterns) == 0 {
		return false
	}
	normFull := filepath.ToSlash(fullPath)
	normRel := filepath.ToSlash(relPath)
	base := path.Base(normFull)

	for _, raw := range patterns {
		pat := strings.TrimSpace(raw)
		if pat == "" {
			continue
		}
		pat = filepath.ToSlash(pat)
		pat = strings.TrimPrefix(pat, "./")
		pat = strings.TrimSuffix(pat, "/")

		if matchGlob(pat, normRel) || matchGlob(pat, normFull) || (!strings.Contains(pat, "/") && matchGlob(pat, base)) {
			return true
		}
	}
	return false
}

// matchGlob supports standard path.Match wildcards plus "**" across directory boundaries.
func matchGlob(pattern, target string) bool {
	pSegs := splitSegments(pattern)
	tSegs := splitSegments(target)
	return matchSegments(pSegs, tSegs)
}

func splitSegments(s string) []string {
	s = strings.TrimPrefix(s, "./")
	if s == "" || s == "." {
		return nil
	}
	return strings.Split(s, "/")
}

func matchSegments(pSegs, tSegs []string) bool {
	for len(pSegs) > 0 {
		if pSegs[0] == "**" {
			// Collapse consecutive "**".
			for len(pSegs) > 1 && pSegs[1] == "**" {
				pSegs = pSegs[1:]
			}
			if len(pSegs) == 1 {
				return true
			}
			for i := 0; i <= len(tSegs); i++ {
				if matchSegments(pSegs[1:], tSegs[i:]) {
					return true
				}
			}
			return false
		}
		if len(tSegs) == 0 {
			return false
		}
		matched, err := path.Match(pSegs[0], tSegs[0])
		if err != nil || !matched {
			return false
		}
		pSegs = pSegs[1:]
		tSegs = tSegs[1:]
	}
	return len(tSegs) == 0
}
