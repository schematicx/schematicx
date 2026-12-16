package run

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/workitem"
)

// DefaultInterval is how often the runner looks for work items to start when nothing wakes it.
const DefaultInterval = 5 * time.Second

// alwaysAllowed are the tools every station's agent gets, as docs/definition.md says.
var alwaysAllowed = []string{"Read", "Grep", "Glob"}

// claude's stream-json lines can carry whole files, far beyond bufio's 64 KiB default.
const maxLineBytes = 10 << 20

// Store keeps runs and their entries.
type Store interface {
	ListWorkItemsWithoutRun(ctx context.Context) ([]workitem.WorkItem, error)
	StartRun(ctx context.Context, letter string, number int, at time.Time, first Entry) (int64, error)
	AddRunEntry(ctx context.Context, runID int64, e Entry) error
	EndRun(ctx context.Context, runID int64, status Status, reason string, at time.Time) error
}

// Runner starts a run for each work item that has none: a worktree of its repo's clone, `claude -p` in it, and the
// output stream stored as entries.
type Runner struct {
	Store      Store
	Definition definition.Definition
	Repos      []config.Repo
	// Home is the schematicx home; worktrees go under its worktrees folder.
	Home string
	// Interval is the time between looks for work; zero means DefaultInterval.
	Interval time.Duration
	Logger   *slog.Logger
	Now      func() time.Time

	wakeOnce sync.Once
	wake     chan struct{}
}

// Wake makes a running Run look for work at once rather than at its next tick. It never blocks.
func (r *Runner) Wake() {
	select {
	case r.wakeChan() <- struct{}{}:
	default:
	}
}

func (r *Runner) wakeChan() chan struct{} {
	r.wakeOnce.Do(func() { r.wake = make(chan struct{}, 1) })
	return r.wake
}

// Run looks for work at once, then on every tick or Wake, until ctx is done, logging each failure.
func (r *Runner) Run(ctx context.Context) {
	interval := r.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	wake := r.wakeChan()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := r.RunOnce(ctx); err != nil && ctx.Err() == nil {
			r.Logger.Error("run work items", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-wake:
		}
	}
}

// RunOnce runs, one after another, every work item that has never had a run, oldest first. A run that cannot start
// or fails is stored as failed; only a failing store ends RunOnce early.
func (r *Runner) RunOnce(ctx context.Context) error {
	items, err := r.Store.ListWorkItemsWithoutRun(ctx)
	if err != nil {
		return err
	}
	for _, w := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.runItem(ctx, w); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) runItem(ctx context.Context, w workitem.WorkItem) error {
	ref := w.Ref()
	factory, station, found := r.station(w)
	started := r.now()
	issue, err := NewEntry(KindIssue, IssueData{
		Title: w.Title, Body: w.Body, Label: station.StartsOn.Label, At: formatTime(started),
	}, started)
	if err != nil {
		return fmt.Errorf("start run of %s: %w", ref, err)
	}
	runID, err := r.Store.StartRun(ctx, w.Letter, w.Number, started, issue)
	if err != nil {
		return err
	}
	log := r.Logger.With("work_item", ref, "run", runID)
	var reason string
	if !found {
		reason = fmt.Sprintf("Station %s of factory %s is not in the definition.", w.Station, w.Factory)
	} else {
		reason, err = r.runAgent(ctx, runID, w, factory, station, log)
		if err != nil {
			return err
		}
	}
	return r.end(context.WithoutCancel(ctx), runID, reason)
}

// end stores the run as done when reason is empty, else as failed with a failed entry saying reason.
func (r *Runner) end(ctx context.Context, runID int64, reason string) error {
	at := r.now()
	if reason == "" {
		return r.Store.EndRun(ctx, runID, Done, "", at)
	}
	failed, err := NewEntry(KindFailed, EndData{At: formatTime(at), Text: reason}, at)
	if err != nil {
		return fmt.Errorf("end run %d: %w", runID, err)
	}
	if err := r.Store.AddRunEntry(ctx, runID, failed); err != nil {
		return err
	}
	return r.Store.EndRun(ctx, runID, Failed, reason, at)
}

// runAgent runs claude for w in a fresh worktree and stores its output; it returns why the run failed, or "" when
// claude exited 0 after a result. Its error is only a failing store.
func (r *Runner) runAgent(ctx context.Context, runID int64, w workitem.WorkItem, factory definition.Factory,
	station definition.Station, log *slog.Logger,
) (string, error) {
	repo, ok := r.repo(w.Repo)
	if !ok {
		return fmt.Sprintf("No clone of %s is in the config.", w.Repo), nil
	}
	claude, err := exec.LookPath("claude")
	if err != nil {
		return "claude is not on PATH.", nil
	}
	ref := w.Ref()
	worktree := filepath.Join(r.Home, "worktrees", ref)
	if out, err := git(ctx, repo.Path, "worktree", "add", "-B", "schematicx/"+ref, worktree); err != nil {
		log.Error("add worktree", "err", err, "output", out)
		return fmt.Sprintf("Could not add a git worktree for %s: %s", ref, firstLine(out, err)), nil
	}
	defer func() {
		if out, err := git(context.WithoutCancel(ctx), repo.Path, "worktree", "remove", "--force", worktree); err != nil {
			log.Error("remove worktree", "err", err, "output", out)
		}
	}()

	cmd := exec.CommandContext(ctx, claude, claudeArgs(w, factory, station)...)
	cmd.Dir = worktree
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	// A grandchild holding a pipe open must not keep Wait blocked once claude is gone.
	cmd.WaitDelay = time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Sprintf("Could not start claude: %v", err), nil
	}
	if err := cmd.Start(); err != nil {
		return fmt.Sprintf("Could not start claude: %v", err), nil
	}
	sawResult, readErr := r.readStream(ctx, runID, stdout, log)
	waitErr := cmd.Wait()
	if readErr != nil {
		return "", readErr
	}
	switch {
	case waitErr != nil:
		return fmt.Sprintf("claude failed: %s", firstLine(stderr.String(), waitErr)), nil
	case !sawResult:
		return "claude exited without a result.", nil
	}
	return "", nil
}

// streamLine is the part of one claude stream-json line the runner reads.
type streamLine struct {
	Type    string `json:"type"`
	Message struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`
	Result string `json:"result"`
}

// readStream stores each assistant text and the result as entries as they arrive and reports whether a result came.
// Its error is only a failing store; a line it cannot read is logged and skipped.
func (r *Runner) readStream(ctx context.Context, runID int64, stdout io.Reader, log *slog.Logger) (bool, error) {
	sawResult := false
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64<<10), maxLineBytes)
	for scanner.Scan() {
		var line streamLine
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			log.Warn("skip a claude output line that is not JSON", "err", err)
			continue
		}
		at := r.now()
		var entries []Entry
		switch line.Type {
		case "assistant":
			for _, c := range line.Message.Content {
				if c.Type == "text" && strings.TrimSpace(c.Text) != "" {
					e, err := NewEntry(KindMessage, MessageData{Text: c.Text}, at)
					if err != nil {
						return sawResult, err
					}
					entries = append(entries, e)
				}
			}
		case "result":
			sawResult = true
			e, err := NewEntry(KindDone, EndData{At: formatTime(at), Text: line.Result}, at)
			if err != nil {
				return sawResult, err
			}
			entries = append(entries, e)
		}
		for _, e := range entries {
			if err := r.Store.AddRunEntry(context.WithoutCancel(ctx), runID, e); err != nil {
				return sawResult, err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		log.Warn("read claude output", "err", err)
		// Drain the rest so claude is not blocked writing to a full pipe.
		_, _ = io.Copy(io.Discard, stdout)
	}
	return sawResult, nil
}

func claudeArgs(w workitem.WorkItem, factory definition.Factory, station definition.Station) []string {
	tools := append([]string{}, alwaysAllowed...)
	for _, t := range station.Tools {
		tools = append(tools, t.Name)
	}
	prompt := station.Prompt + "\n\n# " + w.Title + "\n\n" + w.Body
	args := []string{
		"-p", prompt, "--output-format", "stream-json", "--verbose", "--allowedTools", strings.Join(tools, ","),
	}
	model := station.Model
	if model == "" {
		model = factory.Model
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	return args
}

func (r *Runner) station(w workitem.WorkItem) (definition.Factory, definition.Station, bool) {
	for _, f := range r.Definition.Factories {
		if f.Key != w.Factory {
			continue
		}
		for _, st := range f.Stations {
			if st.Name == w.Station {
				return f, st, true
			}
		}
	}
	return definition.Factory{}, definition.Station{}, false
}

// GitHub treats owner/repo case-insensitively.
func (r *Runner) repo(github string) (config.Repo, bool) {
	for _, repo := range r.Repos {
		if strings.EqualFold(repo.GitHub, github) {
			return repo, true
		}
	}
	return config.Repo{}, false
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return string(out), nil
}

func firstLine(output string, err error) string {
	line, _, _ := strings.Cut(strings.TrimSpace(output), "\n")
	if line = strings.TrimSpace(line); line != "" {
		return line
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.String()
	}
	return err.Error()
}

func (r *Runner) now() time.Time {
	if r.Now == nil {
		return time.Now()
	}
	return r.Now()
}
