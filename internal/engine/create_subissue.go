package engine

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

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
	// GitHub may have made a link it answered with an error, which left the issue recorded as unlinked.
	unlinked, err := s.unlinkedSubissue(ctx, in.Title)
	if err != nil {
		return ToolResult{}, err
	}
	sameTitle := func(sub factory.Ticket) bool {
		return s.inTicketRepo(sub.Key) && strings.TrimSpace(sub.Title) == in.Title
	}
	if i := slices.IndexFunc(subs, sameTitle); i >= 0 {
		existing := subs[i]
		if j := slices.IndexFunc(subs, func(sub factory.Ticket) bool {
			return sameTitle(sub) && keyNumber(sub.Key) == unlinked
		}); unlinked != 0 && j >= 0 {
			existing = subs[j]
			if err := s.recordSubissue(ctx, factory.SubissuePlanned, factory.Ticket{Key: existing.Key, Title: in.Title}); err != nil {
				return ToolResult{}, err
			}
		}
		return ToolResult{Text: fmt.Sprintf("#%d %s already exists as a sub-issue; it is not filed again.",
			keyNumber(existing.Key), existing.Title)}, nil
	}
	blockers := make([]string, 0, len(in.BlockedBy))
	for _, n := range in.BlockedBy {
		if !slices.ContainsFunc(subs, func(sub factory.Ticket) bool { return keyNumber(sub.Key) == n }) {
			return refused(fmt.Sprintf("blocked_by #%d is not a sub-issue of #%d.", n, keyNumber(s.run.TicketKey))), nil
		}
		blocker, refusal, ok := s.subTask(createSubissueName, subs, n)
		if !ok {
			return refusal, nil
		}
		blockers = append(blockers, blocker.Key)
	}
	if unlinked != 0 {
		return s.linkSubissue(ctx, tracker, unlinked, in.Title, blockers)
	}
	attempt, mayExist, err := s.engine.Store.SubissueAttempt(ctx, s.run.ID, in.Title)
	if err != nil {
		return ToolResult{}, err
	}
	if !mayExist {
		newest, err := tracker.Newest(ctx, s.run.TicketKey)
		if err != nil {
			return refused("create_subissue could not reach GitHub, so nothing was created: " + oneLine(err)), nil
		}
		attempt = factory.SubissueAttempt{Title: in.Title, ID: rand.Text(), After: newest}
		// Stored before creating, so that an issue GitHub created but whose answer was lost is found on the next call.
		if err := s.engine.Store.SaveSubissueAttempt(ctx, s.run.ID, attempt); err != nil {
			return ToolResult{}, err
		}
	}
	created, err := tracker.CreateSubTask(ctx, s.run.TicketKey, ticket.NewSubTask{
		Title: in.Title, Text: subissueBody(in), BlockedBy: blockers,
		Attempt: attempt.ID, After: attempt.After, MayExist: mayExist,
	})
	if err != nil && created.Key == "" && !mayExist && !errors.Is(err, ticket.ErrMayExist) {
		if err := s.engine.Store.DeleteSubissueAttempt(ctx, s.run.ID, in.Title); err != nil {
			return ToolResult{}, err
		}
	}
	var blockerProblem string
	var blockerErr *ticket.BlockerError
	if errors.As(err, &blockerErr) {
		blockerProblem = blockerProblemOf(blockerErr)
		err = nil
	}
	switch {
	case errors.Is(err, ticket.ErrUnsupported):
		if err := s.recordNoSubTasks(ctx); err != nil {
			return ToolResult{}, err
		}
		return refused("This work item's tracker cannot create sub-tasks; build the work without them."), nil
	case errors.Is(err, ticket.ErrTicketClosed):
		if err := s.engine.Store.DeleteSubissueAttempt(ctx, s.run.ID, in.Title); err != nil {
			return ToolResult{}, err
		}
		closed := closedSubissue(keyNumber(created.Key), in.Title)
		closed.Text += " Filing the task again creates a new issue."
		return closed, nil
	case errors.Is(err, ticket.ErrMayExist):
		return refused(fmt.Sprintf("create_subissue could not confirm whether GitHub created the issue, so it may exist: "+
			"%s. File the task again with the same title, which looks for that issue before creating one. If that fails "+
			"too, stop the run and name the task, GitHub's reason and the way on: a person can link that issue to #%d, or "+
			"add a sub-issue with this title there, and filing the task again then answers it.",
			oneLine(err), keyNumber(s.run.TicketKey))), nil
	case err != nil && created.Key == "":
		reason := "create_subissue could not create the issue: " + oneLine(err)
		if mayExist {
			reason += ". The issue of an earlier call, whose answer was lost, may still appear; file the task again with " +
				"the same title, which looks for that issue before creating one"
		}
		return refused(reason), nil
	case err != nil:
		if err := s.recordSubissue(ctx, factory.SubissueUnlinked,
			factory.Ticket{Key: created.Key, Title: in.Title}); err != nil {
			return ToolResult{}, err
		}
		if err := s.engine.Store.DeleteSubissueAttempt(ctx, s.run.ID, in.Title); err != nil {
			return ToolResult{}, err
		}
		return refused(fmt.Sprintf("create_subissue created #%d but could not confirm it as a sub-issue of #%d: %s. "+
			"File the task again once. If that fails too, stop the run and name #%d, any other issue created this way "+
			"and GitHub's reason, so a person can link or close them.",
			keyNumber(created.Key), keyNumber(s.run.TicketKey), oneLine(err), keyNumber(created.Key))), nil
	}
	number := keyNumber(created.Key)
	if err := s.recordSubissue(ctx, factory.SubissuePlanned, factory.Ticket{Key: created.Key, Title: in.Title}); err != nil {
		return ToolResult{}, err
	}
	if err := s.engine.Store.DeleteSubissueAttempt(ctx, s.run.ID, in.Title); err != nil {
		return ToolResult{}, err
	}
	if blockerProblem != "" {
		return refused(fmt.Sprintf("Created sub-issue #%d: %s, but %s", number, in.Title, blockerProblem)), nil
	}
	return ToolResult{Text: fmt.Sprintf("Created sub-issue #%d: %s", number, in.Title)}, nil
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

// linkSubissue makes issue number, created earlier for the task titled title, a sub-issue of the work item's issue
// blocked by blockers and answers it as a new task, so filing the task again does not create a second issue. An issue
// closed since is neither linked nor replaced: its entry stays unlinked, so filing the task again says so again.
func (s ToolSet) linkSubissue(ctx context.Context, tracker TicketTracker, number int, title string, blockers []string,
) (ToolResult, error) {
	parent := s.run.TicketKey
	key := parent[:strings.LastIndexByte(parent, '#')+1] + strconv.Itoa(number)
	err := tracker.LinkSubTask(ctx, parent, key, blockers)
	var blockerErr *ticket.BlockerError
	if errors.As(err, &blockerErr) {
		if err := s.recordSubissue(ctx, factory.SubissuePlanned, factory.Ticket{Key: key, Title: title}); err != nil {
			return ToolResult{}, err
		}
		return refused(fmt.Sprintf("Created sub-issue #%d: %s, but %s", number, title, blockerProblemOf(blockerErr))), nil
	}
	if errors.Is(err, ticket.ErrTicketClosed) {
		return closedSubissue(number, title), nil
	}
	if err != nil {
		return refused(fmt.Sprintf("create_subissue could not make #%d, created earlier for this task, a sub-issue "+
			"of #%d: %s. Stop the run and name #%d and GitHub's reason, so a person can link or close it.",
			number, keyNumber(parent), oneLine(err), number)), nil
	}
	if err := s.recordSubissue(ctx, factory.SubissuePlanned, factory.Ticket{Key: key, Title: title}); err != nil {
		return ToolResult{}, err
	}
	return ToolResult{Text: fmt.Sprintf("Created sub-issue #%d: %s", number, title)}, nil
}

func closedSubissue(number int, title string) ToolResult {
	return ToolResult{Text: fmt.Sprintf("#%d %s, created earlier for this task, is closed; it is not filed again.",
		number, title)}
}

// blockerProblemOf says which blocker err could not mark the sub-issue blocked by, and why.
func blockerProblemOf(err *ticket.BlockerError) string {
	return fmt.Sprintf("could not mark it blocked by #%d: %s", keyNumber(err.Blocker),
		commandoutput.FirstLine(err.Err.Error(), err.Err))
}
