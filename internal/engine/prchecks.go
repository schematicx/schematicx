package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/github"
)

// checksReading is the failed checks of a PR's head, or why they could not be read when unread is set.
type checksReading struct {
	failures github.FailedCheckList
	unread   string
}

// failedChecksOf reads the failed checks of commit sha in repo. A failure to read them is said in the reading rather
// than refusing read_pr, since the diff, threads and reviews are still worth showing.
func failedChecksOf(ctx context.Context, pulls Pulls, repo, sha string) checksReading {
	failures, err := pulls.FailedChecks(ctx, repo, sha)
	if err == nil {
		return checksReading{failures: failures}
	}
	var permission *github.PermissionError
	if errors.As(err, &permission) {
		return checksReading{unread: "the token needs the " + permission.Permission + " permission"}
	}
	return checksReading{unread: "GitHub answered: " + commandoutput.FirstLine(err.Error(), err)}
}

// writeFailedChecks writes each of r's failed checks in its own check tag inside a failed_checks tag, escaping their
// text, which may be anyone's, so it cannot close the tags.
func writeFailedChecks(b *strings.Builder, r checksReading) {
	b.WriteString("<failed_checks>\n")
	switch {
	case r.unread != "":
		fmt.Fprintf(b, "The failed checks could not be read: %s.\n", tagEscaper.Replace(r.unread))
	default:
		if r.failures.RunsUnreadable != "" {
			fmt.Fprintf(b, "The check runs after those shown could not be read: %s.\n",
				tagEscaper.Replace(r.failures.RunsUnreadable))
		}
		if r.failures.StatusesUnreadable != "" {
			fmt.Fprintf(b, "The commit statuses could not be read: %s.\n", tagEscaper.Replace(r.failures.StatusesUnreadable))
		}
	}
	if r.unread == "" && len(r.failures.Checks) == 0 {
		switch {
		case r.failures.RunsUnreadable != "":
			b.WriteString("No check run among those read failed.\n")
		case r.failures.StatusesUnreadable != "":
			b.WriteString("No check run on the head commit failed.\n")
		default:
			b.WriteString("No check on the head commit failed.\n")
		}
	}
	for _, f := range r.failures.Checks {
		fmt.Fprintf(b, "<check name=\"%s\"", attrEscaper.Replace(f.Name))
		if f.Step != "" {
			fmt.Fprintf(b, " step=\"%s\"", attrEscaper.Replace(f.Step))
		}
		if f.URL != "" {
			fmt.Fprintf(b, " url=\"%s\"", attrEscaper.Replace(f.URL))
		}
		text := f.Summary
		if f.Log != "" {
			text = f.Log
			fmt.Fprintf(b, " cut_before=\"%d\" cut_after=\"%d\"", f.CutBefore, f.CutAfter)
		}
		if f.LogUnreadable != "" {
			fmt.Fprintf(b, " log_unreadable=\"%s\"", attrEscaper.Replace(f.LogUnreadable))
		}
		fmt.Fprintf(b, ">\n%s\n</check>\n", tagEscaper.Replace(text))
	}
	b.WriteString("</failed_checks>\n")
}
