package engine

import (
	"context"
	"fmt"

	"github.com/schematicx/schematicx/internal/factory"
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
