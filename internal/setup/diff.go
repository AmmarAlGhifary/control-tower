package setup

import (
	"fmt"
	"strings"
)

// unifiedDiff formats a standard unified diff between orig and updated for path.
// Returns "" when the two contents are identical.
func unifiedDiff(path string, orig, updated []byte, origExisted, deleted bool) string {
	if origExisted && !deleted && string(orig) == string(updated) {
		return ""
	}
	if !origExisted && deleted {
		return ""
	}

	oldLabel := "--- a/" + path
	if !origExisted {
		oldLabel = "--- /dev/null"
	}
	newLabel := "+++ b/" + path
	if deleted {
		newLabel = "+++ /dev/null"
	}

	var a, b []string
	if origExisted {
		a = splitLines(string(orig))
	}
	if !deleted {
		b = splitLines(string(updated))
	}

	ops := diffOps(a, b)
	hunks := buildHunks(ops, 3)
	if len(hunks) == 0 {
		return ""
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "%s\n%s\n", oldLabel, newLabel)
	for _, h := range hunks {
		fmt.Fprintf(&sb, "@@ -%d,%d +%d,%d @@\n", h.oldStart, h.oldCount, h.newStart, h.newCount)
		for _, line := range h.lines {
			sb.WriteString(line)
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

type diffOp struct {
	kind byte // ' ', '-', '+'
	text string
	oldI int // 1-based line number in a (0 if '+')
	newI int // 1-based line number in b (0 if '-')
}

func diffOps(a, b []string) []diffOp {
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

	var ops []diffOp
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			ops = append(ops, diffOp{' ', a[i], i + 1, j + 1})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			ops = append(ops, diffOp{'-', a[i], i + 1, 0})
			i++
		default:
			ops = append(ops, diffOp{'+', b[j], 0, j + 1})
			j++
		}
	}
	for ; i < n; i++ {
		ops = append(ops, diffOp{'-', a[i], i + 1, 0})
	}
	for ; j < m; j++ {
		ops = append(ops, diffOp{'+', b[j], 0, j + 1})
	}
	return ops
}

type diffHunk struct {
	oldStart, oldCount int
	newStart, newCount int
	lines              []string
}

func buildHunks(ops []diffOp, ctx int) []diffHunk {
	type span struct{ lo, hi int }
	var spans []span
	for i, op := range ops {
		if op.kind == ' ' {
			continue
		}
		lo := max(0, i-ctx)
		hi := min(len(ops)-1, i+ctx)
		if len(spans) > 0 && lo <= spans[len(spans)-1].hi+1 {
			spans[len(spans)-1].hi = hi
		} else {
			spans = append(spans, span{lo, hi})
		}
	}

	hunks := make([]diffHunk, 0, len(spans))
	for _, sp := range spans {
		var h diffHunk
		for k := sp.lo; k <= sp.hi; k++ {
			op := ops[k]
			switch op.kind {
			case ' ':
				if h.oldStart == 0 {
					h.oldStart = op.oldI
				}
				if h.newStart == 0 {
					h.newStart = op.newI
				}
				h.oldCount++
				h.newCount++
			case '-':
				if h.oldStart == 0 {
					h.oldStart = op.oldI
				}
				h.oldCount++
			case '+':
				if h.newStart == 0 {
					h.newStart = op.newI
				}
				h.newCount++
			}
			h.lines = append(h.lines, string(op.kind)+op.text)
		}
		hunks = append(hunks, h)
	}
	return hunks
}
