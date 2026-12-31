package engine

import (
	"context"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/workitem"
)

// commentPullRequestOnTicket comments the link to PR number of repo, at url, on the Jira ticket of the work item
// letter-number, once per PR, so whoever wrote the ticket finds the PR; a GitHub issue is linked by the PR's own body
// instead. A comment Jira does not take now is kept and tried again by the poller.
func (r *Engine) commentPullRequestOnTicket(ctx context.Context, letter string, workItem int, repo string, number int,
	url string,
) {
	if r.TicketComments == nil {
		return
	}
	w, err := r.Store.WorkItem(ctx, letter, workItem)
	if err != nil {
		r.Logger.Error("read a work item to comment its PR on its ticket", "work_item", factory.Ref(letter, workItem),
			"pr", url, "err", err)
		return
	}
	markdown := fmt.Sprintf("Pull request: [%s#%d](%s)", repo, number, url)
	workitem.CommentOnTicket(ctx, r.TicketComments, r.Store, r.Logger, w, url, markdown, r.now())
}

// unmergedPRInterval and closedPRInterval are how long a Jira ticket's PR is not read again after a read that did not
// find it merged, so that PRs left open or closed for good cost GitHub few reads.
const (
	unmergedPRInterval = 5 * time.Minute
	closedPRInterval   = time.Hour
)

// MirrorPullRequestsOnTickets makes the writes to Jira tickets that their work items' stored PRs still lack: the
// comment with the link of a PR stored just before a restart, and the move to done once the PR is merged, whether or not
// the work item has ended. A PR not merged yet or that could not be read is read again after unmergedPRInterval, and one
// closed without a merge, which can be reopened, after closedPRInterval. A failure is logged; without TicketComments, so
// without Jira, it does nothing.
func (r *Engine) MirrorPullRequestsOnTickets(ctx context.Context) {
	if r.TicketComments == nil {
		return
	}
	prs, err := r.Store.PullRequestsMissingTicketWrites(ctx, factory.JiraTracker, r.now())
	if err != nil {
		if ctx.Err() == nil {
			r.Logger.Error("look for pull requests missing from Jira tickets", "err", err)
		}
		return
	}
	for _, pr := range prs {
		if ctx.Err() != nil {
			return
		}
		if pr.NeedsComment {
			r.commentPullRequestOnTicket(ctx, pr.Letter, pr.Number, pr.Repo, pr.PR, pr.URL)
		}
		if pr.NeedsDone {
			r.setDoneOnceMerged(ctx, pr)
		}
	}
}

func (r *Engine) setDoneOnceMerged(ctx context.Context, pr factory.TicketPullRequest) {
	if r.Pulls == nil || r.Tickets == nil {
		return
	}
	log := r.Logger.With("work_item", factory.Ref(pr.Letter, pr.Number), "repo", pr.Repo, "pr", pr.PR)
	read, err := r.Pulls.PullRequest(ctx, pr.Repo, pr.PR)
	if err != nil {
		if ctx.Err() == nil {
			log.Error("read whether a work item's pull request is merged; trying again later", "err", err)
			r.readPullRequestAgain(ctx, pr, unmergedPRInterval)
		}
		return
	}
	if !read.Merged {
		interval := unmergedPRInterval
		if read.State == "closed" {
			interval = closedPRInterval
		}
		r.readPullRequestAgain(ctx, pr, interval)
		return
	}
	w, err := r.Store.WorkItem(ctx, pr.Letter, pr.Number)
	if err != nil {
		log.Error("read a work item to set its ticket done", "err", err)
		return
	}
	// A work item admitted by an older version has no in progress write, and a workflow may offer done only after it.
	workitem.SetTicketState(ctx, r.Tickets, r.Store, r.Logger, w, ticket.StateChange{State: factory.InProgress}, r.now())
	done := ticket.StateChange{State: factory.Done, Reason: ticket.Completed}
	workitem.SetTicketState(ctx, r.Tickets, r.Store, r.Logger, w, done, r.now())
}

func (r *Engine) readPullRequestAgain(ctx context.Context, pr factory.TicketPullRequest, after time.Duration) {
	if err := r.Store.SetPullRequestNextRead(ctx, pr.Letter, pr.Number, pr.PR, r.now().Add(after)); err != nil {
		r.Logger.Error("keep when to read a work item's pull request again",
			"work_item", factory.Ref(pr.Letter, pr.Number), "pr", pr.PR, "err", err)
	}
}
