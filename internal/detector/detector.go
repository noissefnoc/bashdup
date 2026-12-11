// Package detector finds duplicate functions and statement blocks across shell ASTs,
// merges nested clones, and computes line-based duplication metrics.
package detector

import (
	"encoding/hex"
	"sort"

	"github.com/noissefnoc/bashdup/internal/astnorm"
	"github.com/noissefnoc/bashdup/internal/directive"
	"github.com/noissefnoc/bashdup/internal/parser"
	"mvdan.cc/sh/v3/syntax"
)

// Kind distinguishes function-level clones from statement-window clones.
type Kind string

const (
	KindFunc  Kind = "func"
	KindBlock Kind = "block"
)

// Options configures clone detection thresholds and mode.
type Options struct {
	Mode     astnorm.Mode
	MinStmts int
	MinNodes int
	MinLines int
}

// FileInput pairs a parsed file with its resolved directives.
type FileInput struct {
	File       *parser.ParsedFile
	Directives *directive.FileDirectives
}

// Occurrence identifies a single clone location in a file.
type Occurrence struct {
	File        string `json:"file"`
	AbsPath     string `json:"-"`
	StartLine   int    `json:"start_line"`
	EndLine     int    `json:"end_line"`
	StartOffset uint   `json:"-"`
	EndOffset   uint   `json:"-"`
	FuncName    string `json:"func_name,omitempty"`
}

// Clone represents a group of 2 or more duplicate occurrences sharing an AST hash.
type Clone struct {
	ID          int          `json:"id"`
	Kind        Kind         `json:"kind"`
	Mode        astnorm.Mode `json:"mode"`
	Hash        string       `json:"hash"`
	LineCount   int          `json:"lines"`
	StmtCount   int          `json:"stmts"`
	NodeCount   int          `json:"nodes"`
	Occurrences []Occurrence `json:"occurrences"`
}

// Report aggregates all detected clones and duplication rate statistics.
type Report struct {
	Clones              []Clone
	TotalFiles          int
	TotalEffectiveLines int
	DuplicatedLines     int
	DuplicationPercent  float64
}

type candidateGroup struct {
	kind      Kind
	hash      [32]byte
	stmtCount int
	nodeCount int
	lineCount int
	occs      []Occurrence
}

type segment struct {
	file  *parser.ParsedFile
	stmts []*syntax.Stmt
}

// Detect runs two-layer clone detection (function + statement window) with nested merge.
func Detect(inputs []FileInput, opts Options) Report {
	activeInputs := make([]FileInput, 0, len(inputs))
	totalEffective := 0
	fileByAbs := make(map[string]*parser.ParsedFile, len(inputs))

	for _, in := range inputs {
		if in.File == nil {
			continue
		}
		if in.Directives != nil && in.Directives.IgnoreFile {
			continue
		}
		activeInputs = append(activeInputs, in)
		totalEffective += len(in.File.EffectiveLines)
		fileByAbs[in.File.AbsPath] = in.File
	}

	var rawGroups []*candidateGroup

	// Layer 1: Function-level clones (*syntax.FuncDecl)
	funcBuckets := collectFunctionCandidates(activeInputs, opts)
	for _, g := range funcBuckets {
		pruned := removeSelfOverlaps(g.occs)
		if len(pruned) >= 2 {
			g.occs = pruned
			g.lineCount = minOccurrenceLines(pruned)
			rawGroups = append(rawGroups, g)
		}
	}

	// Layer 2: Statement-window clones ([]*syntax.Stmt) with Apriori seed pruning
	blockBuckets := collectWindowCandidates(activeInputs, opts)
	for _, g := range blockBuckets {
		pruned := removeSelfOverlaps(g.occs)
		if len(pruned) >= 2 {
			g.occs = pruned
			g.lineCount = minOccurrenceLines(pruned)
			rawGroups = append(rawGroups, g)
		}
	}

	// Sort largest/most-significant clones first for nested subsumption merging.
	sort.Slice(rawGroups, func(i, j int) bool {
		a, b := rawGroups[i], rawGroups[j]
		if a.nodeCount != b.nodeCount {
			return a.nodeCount > b.nodeCount
		}
		if a.lineCount != b.lineCount {
			return a.lineCount > b.lineCount
		}
		if a.kind != b.kind {
			return a.kind == KindFunc
		}
		return compareOccurrences(a.occs[0], b.occs[0]) < 0
	})

	var accepted []*candidateGroup
	for _, cand := range rawGroups {
		if isSubsumed(cand, accepted) {
			continue
		}
		accepted = append(accepted, cand)
	}

	// Stable deterministic order for output: by first occurrence location.
	sort.Slice(accepted, func(i, j int) bool {
		if c := compareOccurrences(accepted[i].occs[0], accepted[j].occs[0]); c != 0 {
			return c < 0
		}
		return accepted[i].nodeCount > accepted[j].nodeCount
	})

	clones := make([]Clone, 0, len(accepted))
	dupLineSets := make(map[string]map[int]struct{})

	for idx, g := range accepted {
		clones = append(clones, Clone{
			ID:          idx + 1,
			Kind:        g.kind,
			Mode:        opts.Mode,
			Hash:        hex.EncodeToString(g.hash[:8]),
			LineCount:   g.lineCount,
			StmtCount:   g.stmtCount,
			NodeCount:   g.nodeCount,
			Occurrences: g.occs,
		})
		for _, occ := range g.occs {
			pf := fileByAbs[occ.AbsPath]
			if pf == nil {
				continue
			}
			set := dupLineSets[occ.AbsPath]
			if set == nil {
				set = make(map[int]struct{})
				dupLineSets[occ.AbsPath] = set
			}
			for ln := occ.StartLine; ln <= occ.EndLine; ln++ {
				if pf.EffectiveLines[ln] {
					set[ln] = struct{}{}
				}
			}
		}
	}

	dupLines := 0
	for _, set := range dupLineSets {
		dupLines += len(set)
	}

	pct := 0.0
	if totalEffective > 0 {
		pct = float64(dupLines) / float64(totalEffective) * 100.0
	}

	return Report{
		Clones:              clones,
		TotalFiles:          len(activeInputs),
		TotalEffectiveLines: totalEffective,
		DuplicatedLines:     dupLines,
		DuplicationPercent:  pct,
	}
}

func collectFunctionCandidates(inputs []FileInput, opts Options) map[[32]byte]*candidateGroup {
	buckets := make(map[[32]byte]*candidateGroup)

	for _, in := range inputs {
		syntax.Walk(in.File.AST, func(n syntax.Node) bool {
			stmt, ok := n.(*syntax.Stmt)
			if !ok {
				return true
			}
			decl, ok := stmt.Cmd.(*syntax.FuncDecl)
			if !ok {
				return true
			}
			if in.Directives != nil && in.Directives.IsStmtIgnored(stmt) {
				return false
			}

			startLine := int(stmt.Pos().Line())
			endLine := int(stmt.End().Line())
			lineCount := endLine - startLine + 1
			if lineCount < opts.MinLines {
				return true
			}

			res := astnorm.NormalizeFunc(decl, stmt.Redirs, opts.Mode)
			if res.StmtCount < opts.MinStmts || res.NodeCount < opts.MinNodes {
				return true
			}

			funcName := ""
			if decl.Name != nil {
				funcName = decl.Name.Value
			}
			occ := Occurrence{
				File:        in.File.Path,
				AbsPath:     in.File.AbsPath,
				StartLine:   startLine,
				EndLine:     endLine,
				StartOffset: stmt.Pos().Offset(),
				EndOffset:   stmt.End().Offset(),
				FuncName:    funcName,
			}

			g := buckets[res.Hash]
			if g == nil {
				g = &candidateGroup{
					kind:      KindFunc,
					hash:      res.Hash,
					stmtCount: res.StmtCount,
					nodeCount: res.NodeCount,
				}
				buckets[res.Hash] = g
			}
			g.occs = append(g.occs, occ)
			return true
		})
	}

	return buckets
}

func collectWindowCandidates(inputs []FileInput, opts Options) map[[32]byte]*candidateGroup {
	// Step 1: Extract contiguous non-ignored statement lists from all statement containers.
	var baseSegments []segment
	for _, in := range inputs {
		extractSegments(in.File, in.Directives, &baseSegments)
	}
	if len(baseSegments) == 0 {
		return nil
	}

	// Step 2: Count single-statement local normalized hashes across the entire corpus.
	// Any statement whose single-statement normalized hash appears only once cannot participate
	// in any exact or alpha-equivalent clone window.
	stmtFreq := make(map[[32]byte]int)
	segHashes := make([][][32]byte, len(baseSegments))
	for si, seg := range baseSegments {
		hashes := make([][32]byte, len(seg.stmts))
		for i, st := range seg.stmts {
			h := astnorm.NormalizeStmt(st, opts.Mode).Hash
			hashes[i] = h
			stmtFreq[h]++
		}
		segHashes[si] = hashes
	}

	// Step 3: Split base segments at unique statements (freq < 2) to form candidate segments.
	var candSegs []segment
	for si, seg := range baseSegments {
		start := 0
		for i := range seg.stmts {
			if stmtFreq[segHashes[si][i]] < 2 {
				if i > start {
					candSegs = append(candSegs, segment{
						file:  seg.file,
						stmts: seg.stmts[start:i],
					})
				}
				start = i + 1
			}
		}
		if start < len(seg.stmts) {
			candSegs = append(candSegs, segment{
				file:  seg.file,
				stmts: seg.stmts[start:],
			})
		}
	}
	if len(candSegs) == 0 {
		return nil
	}

	// Step 4: Apriori level-wise window expansion (k = 1, 2, 3, ...).
	// A window of length k at (segIdx, pos) is evaluated only if both (pos, k-1) and (pos+1, k-1)
	// appeared at least twice across the corpus in the previous level.
	type winPos struct {
		segIdx int
		start  int
	}

	buckets := make(map[[32]byte]*candidateGroup)
	alive := make([]map[int]bool, len(candSegs))
	maxSegLen := 0
	for si, seg := range candSegs {
		alive[si] = make(map[int]bool, len(seg.stmts))
		for i := range seg.stmts {
			alive[si][i] = true
		}
		if len(seg.stmts) > maxSegLen {
			maxSegLen = len(seg.stmts)
		}
	}

	for k := 1; k <= maxSegLen; k++ {
		levelMap := make(map[[32]byte][]winPos)
		levelResults := make(map[[32]byte]astnorm.Result)

		for si, seg := range candSegs {
			if len(seg.stmts) < k {
				continue
			}
			for start := 0; start <= len(seg.stmts)-k; start++ {
				if k > 1 {
					if !alive[si][start] || !alive[si][start+1] {
						continue
					}
				}
				res := astnorm.NormalizeStmts(seg.stmts[start:start+k], opts.Mode)
				levelMap[res.Hash] = append(levelMap[res.Hash], winPos{segIdx: si, start: start})
				if _, exists := levelResults[res.Hash]; !exists {
					levelResults[res.Hash] = res
				}
			}
		}

		nextAlive := make([]map[int]bool, len(candSegs))
		anyAlive := false

		for h, positions := range levelMap {
			if len(positions) < 2 {
				continue
			}
			res := levelResults[h]
			for _, wp := range positions {
				if nextAlive[wp.segIdx] == nil {
					nextAlive[wp.segIdx] = make(map[int]bool)
				}
				nextAlive[wp.segIdx][wp.start] = true
				anyAlive = true
			}

			if res.StmtCount < opts.MinStmts || res.NodeCount < opts.MinNodes {
				continue
			}

			for _, wp := range positions {
				seg := candSegs[wp.segIdx]
				first := seg.stmts[wp.start]
				last := seg.stmts[wp.start+k-1]
				// Single FuncDecl statements are handled by Layer 1 (KindFunc) with function names.
				if k == 1 {
					if _, isFunc := first.Cmd.(*syntax.FuncDecl); isFunc {
						continue
					}
				}
				startLine := int(first.Pos().Line())
				endLine := int(last.End().Line())
				if endLine-startLine+1 < opts.MinLines {
					continue
				}

				g := buckets[h]
				if g == nil {
					g = &candidateGroup{
						kind:      KindBlock,
						hash:      h,
						stmtCount: res.StmtCount,
						nodeCount: res.NodeCount,
					}
					buckets[h] = g
				}
				g.occs = append(g.occs, Occurrence{
					File:        seg.file.Path,
					AbsPath:     seg.file.AbsPath,
					StartLine:   startLine,
					EndLine:     endLine,
					StartOffset: first.Pos().Offset(),
					EndOffset:   last.End().Offset(),
				})
			}
		}

		if !anyAlive {
			break
		}
		alive = nextAlive
	}

	return buckets
}

func extractSegments(pf *parser.ParsedFile, fd *directive.FileDirectives, out *[]segment) {
	addList := func(stmts []*syntax.Stmt) {
		var cur []*syntax.Stmt
		for _, st := range stmts {
			if fd != nil && fd.IsStmtIgnored(st) {
				if len(cur) > 0 {
					*out = append(*out, segment{file: pf, stmts: cur})
					cur = nil
				}
				continue
			}
			cur = append(cur, st)
		}
		if len(cur) > 0 {
			*out = append(*out, segment{file: pf, stmts: cur})
		}
	}

	syntax.Walk(pf.AST, func(n syntax.Node) bool {
		switch node := n.(type) {
		case *syntax.File:
			addList(node.Stmts)
		case *syntax.Stmt:
			if fd != nil && fd.IsStmtIgnored(node) {
				return false
			}
		case *syntax.Block:
			addList(node.Stmts)
		case *syntax.Subshell:
			addList(node.Stmts)
		case *syntax.IfClause:
			addList(node.Then)
		case *syntax.WhileClause:
			addList(node.Do)
		case *syntax.ForClause:
			addList(node.Do)
		case *syntax.CaseItem:
			addList(node.Stmts)
		}
		return true
	})
}

func removeSelfOverlaps(occs []Occurrence) []Occurrence {
	sort.Slice(occs, func(i, j int) bool {
		return compareOccurrences(occs[i], occs[j]) < 0
	})

	var kept []Occurrence
	for _, occ := range occs {
		overlaps := false
		for _, prev := range kept {
			if prev.AbsPath == occ.AbsPath && occ.StartOffset < prev.EndOffset && prev.StartOffset < occ.EndOffset {
				overlaps = true
				break
			}
		}
		if !overlaps {
			kept = append(kept, occ)
		}
	}
	return kept
}

func isSubsumed(cand *candidateGroup, accepted []*candidateGroup) bool {
	for _, acc := range accepted {
		if allOccurrencesContained(cand.occs, acc.occs) {
			return true
		}
	}
	return false
}

func allOccurrencesContained(inner, outer []Occurrence) bool {
	for _, in := range inner {
		contained := false
		for _, out := range outer {
			if in.AbsPath == out.AbsPath && in.StartOffset >= out.StartOffset && in.EndOffset <= out.EndOffset {
				contained = true
				break
			}
		}
		if !contained {
			return false
		}
	}
	return true
}

func minOccurrenceLines(occs []Occurrence) int {
	minL := 0
	for i, o := range occs {
		l := o.EndLine - o.StartLine + 1
		if i == 0 || l < minL {
			minL = l
		}
	}
	return minL
}

func compareOccurrences(a, b Occurrence) int {
	if a.File != b.File {
		if a.File < b.File {
			return -1
		}
		return 1
	}
	if a.StartOffset != b.StartOffset {
		if a.StartOffset < b.StartOffset {
			return -1
		}
		return 1
	}
	if a.EndOffset != b.EndOffset {
		if a.EndOffset < b.EndOffset {
			return -1
		}
		return 1
	}
	return 0
}
