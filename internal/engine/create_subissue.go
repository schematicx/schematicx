package engine

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/ticket"
)

func callCreateSubissue(ctx context.Context, s ToolSet, args json.RawMessage) (ToolResult, error) {
	if s.run.TicketKey == "" {
		return noIssue, nil
	}
	in, problem := readSubissueInput(args)
	if problem != "" {
		return refused(problem), nil
	}
	// One call at a time, so an overlapping one with the same title finds what the first created.
	unlock := s.engine.lockRef(createSubissueName + " " + factory.Ref(s.run.Letter, s.run.Number))
	defer unlock()
	tracker, subs, refusal, ok := s.subTasks(ctx, createSubissueName)
	if !ok {
		return refusal, nil
	}
	if isJiraKey(s.run.TicketKey) && utf8.RuneCountInString(in.Title) > maxJiraTitle {
		return refused(fmt.Sprintf("title is at most %d characters for a Jira sub-task.", maxJiraTitle)), nil
	}
	attempt, mayExist, err := s.engine.Store.SubissueAttempt(ctx, s.run.ID, in.Title)
	if err != nil {
		return ToolResult{}, err
	}
	// The tracker may have made a link it answered with an error, which left the issue recorded as unlinked.
	unlinked, err := s.unlinkedSubissue(ctx, in.Title)
	if err != nil {
		return ToolResult{}, err
	}
	sameTitle := func(sub factory.Ticket) bool {
		return s.inTicketRepo(sub.Key) && strings.TrimSpace(sub.Title) == in.Title
	}
	i := slices.IndexFunc(subs, sameTitle)
	alreadyExists := func(sub factory.Ticket) ToolResult {
		return ToolResult{Text: fmt.Sprintf("%s %s already exists as a sub-issue; it is not filed again.",
			s.subTaskName(sub.Key), sub.Title)}
	}
	// A lost Jira sub-task is listed before its blockers are linked, and only its marker tells it from a namesake.
	pendingJira := mayExist && isJiraKey(s.run.TicketKey)
	if i >= 0 && !pendingJira {
		existing := subs[i]
		if j := slices.IndexFunc(subs, func(sub factory.Ticket) bool {
			return sameTitle(sub) && keyNumber(sub.Key) == unlinked
		}); unlinked != 0 && j >= 0 {
			existing = subs[j]
			planned := existing
			planned.Title = in.Title
			if err := s.recordSubissue(ctx, factory.SubissuePlanned, planned); err != nil {
				return ToolResult{}, err
			}
		}
		return alreadyExists(existing), nil
	}
	blockers := make([]string, 0, len(in.BlockedBy))
	for _, n := range in.BlockedBy {
		if !slices.ContainsFunc(subs, func(sub factory.Ticket) bool { return keyNumber(sub.Key) == n }) {
			return refused(fmt.Sprintf("blocked_by %s is not a sub-issue of %s.", s.numberName(n),
				s.subTaskName(s.run.TicketKey))), nil
		}
		blocker, refusal, ok := s.subTask(createSubissueName, subs, n)
		if !ok {
			return refusal, nil
		}
		blockers = append(blockers, blocker.Key)
	}
	if unlinked != 0 {
		return s.linkSubissue(ctx, tracker, factory.Ticket{Key: s.keyInTicketScope(unlinked), Title: in.Title}, blockers)
	}
	if !mayExist {
		newest, err := tracker.Newest(ctx, s.run.TicketKey)
		if err != nil {
			return refused("create_subissue could not reach the tracker, so nothing was created: " + oneLine(err)), nil
		}
		attempt = factory.SubissueAttempt{Title: in.Title, ID: rand.Text(), After: newest}
		// Stored before creating, so that an issue the tracker created but whose answer was lost is found on the next call.
		if err := s.engine.Store.SaveSubissueAttempt(ctx, s.run.ID, attempt); err != nil {
			return ToolResult{}, err
		}
	}
	created, err := tracker.CreateSubTask(ctx, s.run.TicketKey, ticket.NewSubTask{
		Title: in.Title, Text: subissueBody(in), BlockedBy: blockers,
		Attempt: attempt.ID, After: attempt.After, MayExist: mayExist,
	})
	created.Title = in.Title
	if err != nil && created.Key == "" && !mayExist && !errors.Is(err, ticket.ErrMayExist) {
		if err := s.engine.Store.DeleteSubissueAttempt(ctx, s.run.ID, in.Title); err != nil {
			return ToolResult{}, err
		}
	}
	var blockerProblem string
	var blockerErr *ticket.BlockerError
	if errors.As(err, &blockerErr) {
		blockerProblem = s.blockerProblemOf(blockerErr)
		err = nil
	}
	switch {
	case errors.Is(err, ticket.ErrUnsupported):
		if err := s.recordNoSubTasks(ctx); err != nil {
			return ToolResult{}, err
		}
		return refused("This work item's tracker cannot create sub-tasks; build the work without them."), nil
	case errors.Is(err, ticket.ErrNoSubTasks):
		if err := s.recordNoSubTasks(ctx); err != nil {
			return ToolResult{}, err
		}
		return refused("create_subissue could not create the issue: " + oneLine(err) + "; build the work without sub-issues."), nil
	case errors.Is(err, ticket.ErrTicketClosed):
		if err := s.engine.Store.DeleteSubissueAttempt(ctx, s.run.ID, in.Title); err != nil {
			return ToolResult{}, err
		}
		closed := closedSubissue(s.subTaskName(created.Key), in.Title)
		if i < 0 {
			closed.Text += " Filing the task again creates a new issue."
		}
		return closed, nil
	case errors.Is(err, ticket.ErrMayExist) && pendingJira && i >= 0:
		return alreadyExists(subs[i]), nil
	case errors.Is(err, ticket.ErrMayExist) && isJiraKey(s.run.TicketKey):
		return refused(fmt.Sprintf("create_subissue could not confirm whether the tracker created the issue, so it may "+
			"exist: %s. File the task again with the same title, which looks for that issue and creates no second one. If "+
			"that fails too, stop the run and name the task, the tracker's reason and the way on: a person can add a "+
			"sub-task with this title and its blockers to %s, and filing the task again then answers it.",
			oneLine(err), s.subTaskName(s.run.TicketKey))), nil
	case errors.Is(err, ticket.ErrMayExist):
		return refused(fmt.Sprintf("create_subissue could not confirm whether the tracker created the issue, so it may "+
			"exist: %s. File the task again with the same title, which looks for that issue before creating one. If that "+
			"fails too, stop the run and name the task, the tracker's reason and the way on: a person can link that issue "+
			"to %s, or add a sub-issue with this title there, and filing the task again then answers it.",
			oneLine(err), s.subTaskName(s.run.TicketKey))), nil
	case err != nil && created.Key == "":
		reason := "create_subissue could not create the issue: " + oneLine(err)
		if mayExist {
			reason += ". The issue of an earlier call, whose answer was lost, may still appear; file the task again with " +
				"the same title, which looks for that issue "
			if isJiraKey(s.run.TicketKey) {
				reason += "and creates no second one"
			} else {
				reason += "before creating one"
			}
		}
		return refused(reason), nil
	case err != nil:
		if err := s.recordSubissue(ctx, factory.SubissueUnlinked, created); err != nil {
			return ToolResult{}, err
		}
		if err := s.engine.Store.DeleteSubissueAttempt(ctx, s.run.ID, in.Title); err != nil {
			return ToolResult{}, err
		}
		name := s.subTaskName(created.Key)
		return refused(fmt.Sprintf("create_subissue created %s but could not confirm it as a sub-issue of %s: %s. "+
			"File the task again once. If that fails too, stop the run and name %[1]s, any other issue created this way "+
			"and the tracker's reason, so a person can link or close them.",
			name, s.subTaskName(s.run.TicketKey), oneLine(err))), nil
	}
	name := s.subTaskName(created.Key)
	if err := s.recordSubissue(ctx, factory.SubissuePlanned, created); err != nil {
		return ToolResult{}, err
	}
	if err := s.engine.Store.DeleteSubissueAttempt(ctx, s.run.ID, in.Title); err != nil {
		return ToolResult{}, err
	}
	if blockerProblem != "" {
		return refused(fmt.Sprintf("Created sub-issue %s: %s, but %s", name, in.Title, blockerProblem)), nil
	}
	return ToolResult{Text: fmt.Sprintf("Created sub-issue %s: %s", name, in.Title)}, nil
}

// unlinkedSubissue is the number of the latest issue a run of the work item created for a task titled title without
// making it a sub-issue since, 0 when there is none. Every run counts, as a retry is a new run of the same plan.
func (s ToolSet) unlinkedSubissue(ctx context.Context, title string) (int, error) {
	entries, err := s.engine.Store.WorkItemEntries(ctx, s.run.Letter, s.run.Number, factory.KindSubissue)
	if err != nil {
		return 0, fmt.Errorf("read the sub-issues of %s: %w", factory.Ref(s.run.Letter, s.run.Number), err)
	}
	number := 0
	for _, e := range entries {
		var data factory.SubissueData
		if json.Unmarshal(e.Data, &data) != nil || data.Title != title {
			continue
		}
		switch {
		case data.Action == factory.SubissueUnlinked:
			number = data.Number
		case data.Action == factory.SubissuePlanned && data.Number == number:
			number = 0
		}
	}
	return number, nil
}

// linkSubissue makes sub, created earlier for the task with its title, a sub-issue of the work item's issue blocked by
// blockers and answers it as a new task, so filing the task again does not create a second issue. An issue closed since
// is neither linked nor replaced: its entry stays unlinked, so filing the task again says so again. Once sub is linked
// or found closed, no attempt to create it is kept.
func (s ToolSet) linkSubissue(ctx context.Context, tracker TicketTracker, sub factory.Ticket, blockers []string,
) (ToolResult, error) {
	parent := s.run.TicketKey
	title := sub.Title
	name := s.subTaskName(sub.Key)
	planned := func() error {
		if err := s.recordSubissue(ctx, factory.SubissuePlanned, sub); err != nil {
			return err
		}
		return s.engine.Store.DeleteSubissueAttempt(ctx, s.run.ID, title)
	}
	err := tracker.LinkSubTask(ctx, parent, sub.Key, blockers)
	var blockerErr *ticket.BlockerError
	if errors.As(err, &blockerErr) {
		if err := planned(); err != nil {
			return ToolResult{}, err
		}
		return refused(fmt.Sprintf("Created sub-issue %s: %s, but %s", name, title, s.blockerProblemOf(blockerErr))), nil
	}
	if errors.Is(err, ticket.ErrTicketClosed) {
		return closedSubissue(name, title), s.engine.Store.DeleteSubissueAttempt(ctx, s.run.ID, title)
	}
	if err != nil {
		return refused(fmt.Sprintf("create_subissue could not make %s, created earlier for this task, a sub-issue "+
			"of %s: %s. Stop the run and name %[1]s and the tracker's reason, so a person can link or close it.",
			name, s.subTaskName(parent), oneLine(err))), nil
	}
	if err := planned(); err != nil {
		return ToolResult{}, err
	}
	return ToolResult{Text: fmt.Sprintf("Created sub-issue %s: %s", name, title)}, nil
}

func closedSubissue(name, title string) ToolResult {
	return ToolResult{Text: fmt.Sprintf("%s %s, created earlier for this task, is closed; it is not filed again.",
		name, title)}
}

// blockerProblemOf says which blocker err could not mark the sub-issue blocked by, and why.
func (s ToolSet) blockerProblemOf(err *ticket.BlockerError) string {
	return fmt.Sprintf("could not mark it blocked by %s: %s", s.subTaskName(err.Blocker),
		commandoutput.FirstLine(err.Err.Error(), err.Err))
}
