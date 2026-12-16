package run

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// maxSlug is the longest slug branchFor puts after the work item's ref, as BranchNames.kt of the Kotlin engine has it.
const maxSlug = 30

// fallbackSlug stands in for a title with no letters, so a branch name never ends in a bare number.
const fallbackSlug = "issue"

// branchPrefix is the start every branch of the work item ref has; the trailing dash keeps G-1's from matching G-12's.
func branchPrefix(ref string) string {
	return "schematicx/" + ref + "-"
}

// branchFor is the name of the branch a first visit to the work item ref titled title makes. A slug shaped like a
// spawn's gets fallbackSlug in front, so findBranch never mistakes the work item's branch for a spawn's.
func branchFor(ref, title string) string {
	slug := slugFor(title)
	if spawnSlug.MatchString(slug) {
		slug = fallbackSlug + "-" + slug
	}
	return branchPrefix(ref) + slug
}

// spawnSlug matches what spawnBranchFor puts after the work item's prefix.
var spawnSlug = regexp.MustCompile(`^spawn-[a-z0-9]+(-[a-z0-9]+)*-[0-9]+$`)

// spawnBranchFor is the local branch of the spawned agent number at station on the work item ref. Agent numbers count
// per station, so the station keeps two stations' agents of one number apart.
func spawnBranchFor(ref, station string, number int) string {
	return branchPrefix(ref) + "spawn-" + station + "-" + strconv.Itoa(number)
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

// findBranch returns the clone's branch with the work item ref's prefix that is not a spawn's, or "" when it has none.
func findBranch(ctx context.Context, clone, ref string) (string, error) {
	// Not refname:short: git prints heads/<branch> for it when a tag shares the branch's name.
	out, err := git(ctx, clone, "for-each-ref", "--format=%(refname)", "refs/heads/"+branchPrefix(ref)+"*")
	if err != nil {
		return "", fmt.Errorf("find branch of %s: %s", ref, firstLine(out, err))
	}
	for line := range strings.SplitSeq(out, "\n") {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "refs/heads/"); ok &&
			strings.HasPrefix(name, branchPrefix(ref)) && !spawnSlug.MatchString(strings.TrimPrefix(name, branchPrefix(ref))) {
			return name, nil
		}
	}
	return "", nil
}

// defaultBranch is the name of the branch origin's HEAD points at.
func defaultBranch(ctx context.Context, clone string) (string, error) {
	out, err := git(ctx, clone, "ls-remote", "--symref", "origin", "HEAD")
	if err != nil {
		return "", errors.New(firstLine(out, err))
	}
	for line := range strings.SplitSeq(out, "\n") {
		target, ok := strings.CutPrefix(line, "ref: refs/heads/")
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(target, "\t")
		return name, nil
	}
	return "", errors.New("origin has no HEAD branch")
}
