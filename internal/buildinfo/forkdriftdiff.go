package buildinfo

// 4z fork-owned. The line comparison behind the kernel drift check: the
// changed regions of a hooked file, and the marker rule that reads them.

import (
	"fmt"
	"strings"
)

// ForkHunk is one changed region between the upstream and the fork's copy:
// upstream lines [upFrom, upTo) became fork lines [forkFrom, forkTo), zero-based
// and half-open. An empty range is a pure insertion or deletion.
type ForkHunk struct {
	UpFrom, UpTo     int
	ForkFrom, ForkTo int
}

// Where names the hunk's added lines for a message: "第 a–b 行", or "第 a 行"
// when it replaced one line, or "第 a 行之前" for a pure deletion.
func (h ForkHunk) Where() string {
	switch {
	case h.ForkTo > h.ForkFrom+1:
		return fmt.Sprintf("第 %d–%d 行", h.ForkFrom+1, h.ForkTo)
	case h.ForkTo == h.ForkFrom+1:
		return fmt.Sprintf("第 %d 行", h.ForkFrom+1)
	}
	return fmt.Sprintf("第 %d 行之前", h.ForkFrom+1)
}

// kernelEdit is one maximal run of consecutive edits.
type kernelEdit struct {
	aFrom, aTo int
	bFrom, bTo int
}

// changeSizes counts the added and removed lines between two files.
func changeSizes(up, fork []byte) (added, removed int) {
	for _, e := range diffKernelLines(kernelLines(up), kernelLines(fork)) {
		added += e.bTo - e.bFrom
		removed += e.aTo - e.aFrom
	}
	return added, removed
}

// unmarkedHunks returns the changed regions of a hooked file whose added lines
// carry no marker: a hunk the reader of the kernel source cannot tell from the
// upstream's own text. Lines are compared after the shared head and tail are
// dropped, so a change at either end is still found.
func unmarkedHunks(up, fork []byte) []ForkHunk {
	a, b := kernelLines(up), kernelLines(fork)
	head := 0
	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	var hunks []ForkHunk
	for _, e := range diffKernelLines(a[head:len(a)-tail], b[head:len(b)-tail]) {
		h := ForkHunk{UpFrom: e.aFrom + head, UpTo: e.aTo + head, ForkFrom: e.bFrom + head, ForkTo: e.bTo + head}
		if n := len(hunks); n > 0 && h.UpFrom-hunks[n-1].UpTo < ForkHunkGap {
			// Fewer than ForkHunkGap unchanged lines between two edits: one
			// hunk to a reader, so one marker has to cover both.
			hunks[n-1].UpTo, hunks[n-1].ForkTo = h.UpTo, h.ForkTo
			continue
		}
		hunks = append(hunks, h)
	}
	var unmarked []ForkHunk
	for _, h := range hunks {
		marked := false
		for _, line := range b[h.ForkFrom:h.ForkTo] {
			if strings.Contains(line, ForkMarker) {
				marked = true
				break
			}
		}
		if !marked {
			unmarked = append(unmarked, h)
		}
	}
	return unmarked
}

// kernelLines splits a file into lines; a trailing newline ends the last line
// instead of starting an empty one.
func kernelLines(data []byte) []string {
	lines := strings.Split(string(data), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// kernelTraceStep is the frontier array of one step of the diff, kept only
// over the range a later step reads.
type kernelTraceStep struct {
	base int
	vals []int
}

// diffKernelLines is Myers' shortest edit script over lines: the maximal runs
// of consecutive edits, oldest first. Equal inputs answer nil.
func diffKernelLines(a, b []string) []kernelEdit {
	n, m := len(a), len(b)
	if n == 0 && m == 0 {
		return nil
	}
	offset := n + m
	v := make([]int, 2*offset+1)
	var trace []kernelTraceStep
	done := false
	for d := 0; d <= n+m && !done; d++ {
		// The values step d (and its backtrack) read are k in [-d-1, d+1].
		lo, hi := offset-d-1, offset+d+1
		if lo < 0 {
			lo = 0
		}
		if hi > 2*offset {
			hi = 2 * offset
		}
		trace = append(trace, kernelTraceStep{base: lo, vals: append([]int(nil), v[lo:hi+1]...)})
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
				x = v[offset+k+1]
			} else {
				x = v[offset+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[offset+k] = x
			if x >= n && y >= m {
				done = true
				break
			}
		}
	}
	// Walk the path back from (n, m): every step is one edit, the diagonal
	// runs between two steps are the matching lines.
	x, y := n, m
	newest := make([]kernelEdit, 0, len(trace))
	for d := len(trace) - 1; d > 0; d-- {
		step := trace[d]
		k := x - y
		var prevK int
		if k == -d || (k != d && step.vals[offset+k-1-step.base] < step.vals[offset+k+1-step.base]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := step.vals[offset+prevK-step.base]
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			x--
			y--
		}
		newest = append(newest, kernelEdit{aFrom: prevX, aTo: x, bFrom: prevY, bTo: y})
		x, y = prevX, prevY
	}
	var edits []kernelEdit
	for i := len(newest) - 1; i >= 0; i-- {
		e := newest[i]
		if last := len(edits) - 1; last >= 0 && edits[last].aTo == e.aFrom && edits[last].bTo == e.bFrom {
			edits[last].aTo, edits[last].bTo = e.aTo, e.bTo
			continue
		}
		edits = append(edits, e)
	}
	return edits
}
