package drift

import (
	"fmt"
	"strings"
)

type diffOp uint8

const (
	opEqual diffOp = iota
	opDelete
	opInsert
)

type diffLine struct {
	op   diffOp
	text string
	aIdx int // 1-based line number in A (0 if insert)
	bIdx int // 1-based line number in B (0 if delete)
}

// UnifiedDiff generates a standard unified diff between two multi-line texts without external dependencies.
func UnifiedDiff(fromLabel, toLabel, aText, bText string, contextLines int) string {
	aLines := splitNonEmptyLines(aText)
	bLines := splitNonEmptyLines(bText)
	edits := computeEdits(aLines, bLines)

	hasChange := false
	for _, e := range edits {
		if e.op != opEqual {
			hasChange = true
			break
		}
	}
	if !hasChange {
		return ""
	}

	if contextLines < 0 {
		contextLines = 0
	}

	// Find contiguous edit index spans grouped by contextLines.
	type span struct{ start, end int }
	var hunks []span
	for i, e := range edits {
		if e.op == opEqual {
			continue
		}
		lo := max(0, i-contextLines)
		hi := min(len(edits), i+contextLines+1)
		if len(hunks) > 0 && lo <= hunks[len(hunks)-1].end {
			if hi > hunks[len(hunks)-1].end {
				hunks[len(hunks)-1].end = hi
			}
		} else {
			hunks = append(hunks, span{start: lo, end: hi})
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "--- %s\n", fromLabel)
	fmt.Fprintf(&b, "+++ %s\n", toLabel)

	for _, h := range hunks {
		aStart, aCount := 0, 0
		bStart, bCount := 0, 0
		for i := h.start; i < h.end; i++ {
			e := edits[i]
			switch e.op {
			case opEqual:
				if aStart == 0 {
					aStart = e.aIdx
				}
				if bStart == 0 {
					bStart = e.bIdx
				}
				aCount++
				bCount++
			case opDelete:
				if aStart == 0 {
					aStart = e.aIdx
				}
				aCount++
			case opInsert:
				if bStart == 0 {
					bStart = e.bIdx
				}
				bCount++
			}
		}
		if aStart == 0 {
			aStart = 1
		}
		if bStart == 0 {
			bStart = 1
		}
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", aStart, aCount, bStart, bCount)
		for i := h.start; i < h.end; i++ {
			e := edits[i]
			switch e.op {
			case opEqual:
				b.WriteString(" " + e.text + "\n")
			case opDelete:
				b.WriteString("-" + e.text + "\n")
			case opInsert:
				b.WriteString("+" + e.text + "\n")
			}
		}
	}

	return strings.TrimRight(b.String(), "\n")
}

func splitNonEmptyLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func computeEdits(a, b []string) []diffLine {
	n, m := len(a), len(b)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	var edits []diffLine
	i, j := 0, 0
	for i < n && j < m {
		if a[i] == b[j] {
			edits = append(edits, diffLine{op: opEqual, text: a[i], aIdx: i + 1, bIdx: j + 1})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			edits = append(edits, diffLine{op: opDelete, text: a[i], aIdx: i + 1})
			i++
		} else {
			edits = append(edits, diffLine{op: opInsert, text: b[j], bIdx: j + 1})
			j++
		}
	}
	for ; i < n; i++ {
		edits = append(edits, diffLine{op: opDelete, text: a[i], aIdx: i + 1})
	}
	for ; j < m; j++ {
		edits = append(edits, diffLine{op: opInsert, text: b[j], bIdx: j + 1})
	}
	return edits
}
