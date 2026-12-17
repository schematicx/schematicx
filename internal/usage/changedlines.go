// Package usage measures what the factory's work cost and produced: the size of each merged pull request.
package usage

import (
	"path"
	"slices"
	"strings"
	"time"
)

// PullRequestSize is a merged pull request's changed lines, measured at its squash commit on the default branch.
type PullRequestSize struct {
	Repo         string
	Number       int
	MergeCommit  string
	Title        string
	MergedAt     time.Time
	ChangedLines int
}

// IsGeneratedPath reports whether a path's changes are generated rather than written: lockfiles, test snapshots and
// the downloaded design.
func IsGeneratedPath(p string) bool {
	name := path.Base(p)
	return name == "package-lock.json" ||
		strings.HasSuffix(name, ".lock") ||
		strings.HasSuffix(name, ".snap") ||
		slices.Contains(strings.Split(p, "/"), "__snapshots__") ||
		strings.HasPrefix(p, "design/")
}

type hunk struct{ added, deleted []string }

type fileDiff struct {
	path  string
	hunks []*hunk
}

// ChangedLines is the lines a change really touched, from its unified diff taken with whitespace ignored
// (`git diff -w`). Blank lines are left out. An added line whose trimmed text equals a deleted line's anywhere in the
// change is moved code: the pair drops out, each deleted line pairing once. In each hunk the rest counts as
// max(added, deleted), so a modified line counts once. Files of IsGeneratedPath and binary files (which have no hunks)
// count nothing. Recreates changedLines of usage/ChangedLines.kt at 723c29a5.
func ChangedLines(diff string) int {
	var hunks []*hunk
	for _, f := range parse(diff) {
		if f.path == "" || !IsGeneratedPath(f.path) {
			hunks = append(hunks, f.hunks...)
		}
	}
	addedCounts := map[string]int{}
	deletedCounts := map[string]int{}
	for _, h := range hunks {
		for _, l := range h.added {
			addedCounts[l]++
		}
		for _, l := range h.deleted {
			deletedCounts[l]++
		}
	}
	addsLeft := map[string]int{}
	deletesLeft := map[string]int{}
	for text, n := range deletedCounts {
		pairs := min(n, addedCounts[text])
		addsLeft[text] = pairs
		deletesLeft[text] = pairs
	}
	total := 0
	for _, h := range hunks {
		total += max(countUnpaired(addsLeft, h.added), countUnpaired(deletesLeft, h.deleted))
	}
	return total
}

// countUnpaired counts the lines that take no pair from left, the pairs still to drop per text, in order.
func countUnpaired(left map[string]int, lines []string) int {
	n := 0
	for _, l := range lines {
		if left[l] > 0 {
			left[l]--
			continue
		}
		n++
	}
	return n
}

func parse(diff string) []*fileDiff {
	var files []*fileDiff
	var file *fileDiff
	var current *hunk
	for line := range strings.SplitSeq(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			file = &fileDiff{}
			if _, p, ok := strings.Cut(line, " b/"); ok {
				file.path = p
			}
			files = append(files, file)
			current = nil
		case current == nil && (strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ")):
			if p, ok := pathOf(line[4:]); ok && file != nil {
				file.path = p
			}
		case strings.HasPrefix(line, "@@"):
			current = &hunk{}
			if file != nil {
				file.hunks = append(file.hunks, current)
			}
		case current != nil && strings.HasPrefix(line, "+"):
			if text := strings.TrimSpace(line[1:]); text != "" {
				current.added = append(current.added, text)
			}
		case current != nil && strings.HasPrefix(line, "-"):
			if text := strings.TrimSpace(line[1:]); text != "" {
				current.deleted = append(current.deleted, text)
			}
		}
	}
	return files
}

// pathOf is the path on one side of a file's ---/+++ header, false for /dev/null.
func pathOf(side string) (string, bool) {
	side = strings.TrimRight(side, "\t")
	if side == "/dev/null" {
		return "", false
	}
	if p, ok := strings.CutPrefix(side, "a/"); ok {
		return p, true
	}
	return strings.TrimPrefix(side, "b/"), true
}
