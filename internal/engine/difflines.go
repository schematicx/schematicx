package engine

import (
	"strconv"
	"strings"
)

// newSideLines reads a unified diff as git renders it and answers, for each file the diff names by its new path, the
// lines of its new side a review comment can be on: the added and context lines of its hunks. A file the diff names
// with no hunk, such as a pure rename, maps to an empty set; a deleted file is left out, as it has no new side.
func newSideLines(diff string) map[string]map[int]bool {
	files := map[string]map[int]bool{}
	var lines map[int]bool
	var path string
	line, oldLeft, newLeft := 0, 0, 0
	for _, text := range strings.Split(diff, "\n") {
		if oldLeft > 0 || newLeft > 0 {
			switch {
			case strings.HasPrefix(text, "+"):
				lines[line] = true
				line++
				newLeft--
			case strings.HasPrefix(text, "-"):
				oldLeft--
			case strings.HasPrefix(text, " "), text == "":
				lines[line] = true
				line++
				oldLeft--
				newLeft--
			}
			continue
		}
		switch {
		case strings.HasPrefix(text, "diff --git "):
			lines = map[int]bool{}
			path = gitHeaderNewPath(strings.TrimPrefix(text, "diff --git "))
			files[path] = lines
		case strings.HasPrefix(text, "rename to "):
			delete(files, path)
			path = gitPath(strings.TrimPrefix(text, "rename to "))
			files[path] = lines
		case strings.HasPrefix(text, "+++ b/"), strings.HasPrefix(text, `+++ "b/`):
			delete(files, path)
			// Git ends a "+++" name holding a space with a TAB; a name never ends in a real one, as git would quote it.
			path = strings.TrimPrefix(gitPath(strings.TrimSuffix(strings.TrimPrefix(text, "+++ "), "\t")), "b/")
			files[path] = lines
		case strings.HasPrefix(text, "deleted file mode"), text == "+++ /dev/null":
			delete(files, path)
		case strings.HasPrefix(text, "@@ ") && lines != nil:
			var ok bool
			if line, oldLeft, newLeft, ok = hunkHeader(text); !ok {
				oldLeft, newLeft = 0, 0
			}
		}
	}
	return files
}

// gitHeaderNewPath is the new path in the "a/<old> b/<new>" of a "diff --git" line, either path quoted or not.
func gitHeaderNewPath(paths string) string {
	if strings.HasSuffix(paths, `"`) {
		if i := strings.LastIndex(paths, ` "b/`); i >= 0 {
			return strings.TrimPrefix(gitPath(paths[i+1:]), "b/")
		}
	}
	_, path, _ := strings.Cut(paths, " b/")
	return path
}

// gitPath decodes a path git quoted, as it quotes one with a byte outside printable ASCII, a quote or a backslash, in
// C's escapes, which Go's string literals share; an unquoted path is answered as it is.
func gitPath(path string) string {
	if !strings.HasPrefix(path, `"`) {
		return path
	}
	if decoded, err := strconv.Unquote(path); err == nil {
		return decoded
	}
	return path
}

// hunkHeader reads "@@ -a,b +c,d @@" into the new side's first line c and the old and new sides' lengths b and d,
// each 1 when left out, as git leaves it out for a one-line side.
func hunkHeader(text string) (start, oldCount, newCount int, ok bool) {
	ranges, _, found := strings.Cut(strings.TrimPrefix(text, "@@ "), " @@")
	if !found {
		return 0, 0, 0, false
	}
	oldRange, newRange, found := strings.Cut(ranges, " ")
	if !found || !strings.HasPrefix(oldRange, "-") || !strings.HasPrefix(newRange, "+") {
		return 0, 0, 0, false
	}
	_, oldCount, ok = hunkRange(oldRange[1:])
	if !ok {
		return 0, 0, 0, false
	}
	start, newCount, ok = hunkRange(newRange[1:])
	return start, oldCount, newCount, ok
}

func hunkRange(text string) (start, count int, ok bool) {
	first, length, hasLength := strings.Cut(text, ",")
	start, err := strconv.Atoi(first)
	if err != nil {
		return 0, 0, false
	}
	count = 1
	if hasLength {
		if count, err = strconv.Atoi(length); err != nil {
			return 0, 0, false
		}
	}
	return start, count, true
}
