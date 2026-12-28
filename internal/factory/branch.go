package factory

import (
	"regexp"
	"strconv"
	"strings"
)

// maxSlug is the longest slug BranchFor puts after the work item's ref, as BranchNames.kt of the Kotlin engine has it.
const maxSlug = 30

// fallbackSlug stands in for a title with no letters, so a branch name never ends in a bare number.
const fallbackSlug = "issue"

// BranchPrefix is the start every branch of the work item ref has; the trailing dash keeps G-1's from matching G-12's.
func BranchPrefix(ref string) string {
	return "schematicx/" + ref + "-"
}

// BranchFor is the name of the branch a first visit to the work item ref titled title makes. A slug shaped like a
// spawn's gets fallbackSlug in front, so FindBranch never mistakes the work item's branch for a spawn's.
func BranchFor(ref, title string) string {
	slug := slugFor(title)
	if spawnSlug.MatchString(slug) {
		slug = fallbackSlug + "-" + slug
	}
	return BranchPrefix(ref) + slug
}

// spawnSlug matches what SpawnBranchFor puts after the work item's prefix.
var spawnSlug = regexp.MustCompile(`^spawn-[a-z0-9]+(-[a-z0-9]+)*-[0-9]+$`)

// SpawnBranchFor is the local branch of the spawned agent number at station on the work item ref. Agent numbers count
// per station, so the station keeps two stations' agents of one number apart.
func SpawnBranchFor(ref, station string, number int) string {
	return BranchPrefix(ref) + "spawn-" + station + "-" + strconv.Itoa(number)
}

// slugFor is title's lowercase words, runs of ASCII letters and digits, joined by dashes and cut to maxSlug characters
// without a trailing dash; a title with no letters gives fallbackSlug.
func slugFor(title string) string {
	var words []string
	var word strings.Builder
	for _, c := range strings.ToLower(title) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			word.WriteRune(c)
			continue
		}
		if word.Len() > 0 {
			words = append(words, word.String())
			word.Reset()
		}
	}
	if word.Len() > 0 {
		words = append(words, word.String())
	}
	slug := strings.Join(words, "-")
	if len(slug) > maxSlug {
		slug = strings.TrimRight(slug[:maxSlug], "-")
	}
	if !strings.ContainsFunc(slug, func(c rune) bool { return c >= 'a' && c <= 'z' }) {
		return fallbackSlug
	}
	return slug
}

// IsWorkItemBranch reports whether branch is the work item ref's own branch: its prefix, and not a spawn's.
func IsWorkItemBranch(branch, ref string) bool {
	slug, ok := strings.CutPrefix(branch, BranchPrefix(ref))
	return ok && slug != "" && !spawnSlug.MatchString(slug)
}

// IsSpawnSlug reports whether slug, a branch name after the work item's prefix, is a spawned agent's.
func IsSpawnSlug(slug string) bool {
	return spawnSlug.MatchString(slug)
}
