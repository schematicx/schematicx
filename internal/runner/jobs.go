package runner

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// Jobs hands agent turns to runners as jobs and takes their output back as reports, numbered from 1 for each job, the
// last carrying the turn's end. The answers to extensions and reports carry the job's stop once the turn is to end. It
// also hands out actions in the runner's folders as jobs, each answered once.
type Jobs interface {
	// Announce tells that holder takes jobs as its announcement says; a later announcement replaces the earlier one.
	Announce(ctx context.Context, holder string, a Announcement) error
	// HeldPlaces answers how many runs hold a place on holder, so that a draining holder learns when none does.
	HeldPlaces(ctx context.Context, holder string) (int, error)
	// TakeJob gives holder a job no runner took, waiting for one until ctx ends: its id and its turn's request, or
	// false when ctx ended first.
	TakeJob(ctx context.Context, holder string) (jobID int64, req TurnRequest, ok bool, err error)
	// ExtendJob extends holder's lease on job jobID and answers its new end, or false when it is refused: holder does
	// not hold the job, the job has ended or its lease has passed. It may wait, up to about the interval at which a
	// holder extends, for the turn to be stopped, and answers the stop once it is.
	ExtendJob(ctx context.Context, holder string, jobID int64) (until time.Time, ok bool, stop *TurnStop, err error)
	// ReportJob sends report number of job jobID: outputs and the session named so far, and with end, the turn's end
	// as the last report. It answers stored, or not stored with expected 0 when the report was stored before, or with
	// the number the job waits for when this one came too early, and the turn's stop once it is to end.
	ReportJob(ctx context.Context, holder string, jobID, number int64, outputs []Output, session string, end *TurnEnd,
	) (stored bool, expected int64, stop *TurnStop, err error)
	// TakeAction gives holder an action no runner took, waiting for one until ctx ends: its job's id and its request,
	// or false when ctx ended first.
	TakeAction(ctx context.Context, holder string) (jobID int64, req ActionRequest, ok bool, err error)
	// AnswerAction stores answer as the answer of the action jobID that holder took and ends it; an answer from
	// another holder, or to an action that has ended or whose deadline passed, is refused.
	AnswerAction(ctx context.Context, holder string, jobID int64, answer ActionAnswer) error
}

// Announcement is what a runner tells of itself when it starts taking jobs.
type Announcement struct {
	// Places is how many runs it works for at once.
	Places int
	// Unavailable is, by provider, why that provider's program cannot be found; a provider not in it can be started.
	Unavailable map[string]string
	// Draining is that it takes no new run's place, while the runs holding its places keep them until they end.
	Draining bool
	// Session names one start of the runner. Once a session announced itself draining, its announcements without
	// draining are ignored, since they can only be earlier ones that reached the engine late.
	Session string
}

// TurnStop is why the turn of a held job is to end. Its runner ends the turn's program and still sends its last
// report.
type TurnStop struct {
	Cause StopCause
	// Reason is the person's reason, when Cause is StopRequested.
	Reason string
}

// StopCause is what ended a turn.
type StopCause string

// The causes a turn is stopped for.
const (
	// StopRequested is a stop of the run, with its reason.
	StopRequested StopCause = "stopped"
	// StopTimeLimit is the station's time limit.
	StopTimeLimit StopCause = "time_limit"
	// StopFinished is the grace after the agent called finish.
	StopFinished StopCause = "finished"
	// StopAbandoned is the engine no longer waiting for the turn, as when it shuts down.
	StopAbandoned StopCause = "abandoned"
)

// DefaultHolder is the holder Local takes jobs as when its Holder is "".
const DefaultHolder = "local"

// DefaultExtendEvery is how often Local extends the lease of each job it holds when its ExtendEvery is zero: a third
// of engine.DefaultJobLease, so that one late or failed extension does not lose the job.
const DefaultExtendEvery = 10 * time.Second

// DefaultTakeRetry is how long Local waits to take a job again after a take failed, when its TakeRetry is zero.
const DefaultTakeRetry = time.Second

// DefaultShutdownReportLimit is how long Local gives a turn's reports, its end and each answer it sends after its
// context ended, when its ShutdownReportLimit is zero.
const DefaultShutdownReportLimit = 5 * time.Second

// DefaultDrainPoll is how often a draining Local asks Jobs how many runs hold its places, when its DrainPoll is zero.
const DefaultDrainPoll = time.Second

// maxRefusals is how many times in a row a report may be refused before Local gives the job up.
const maxRefusals = 3

// Local is the program's own runner: it announces itself to Jobs as Holder with Places, then takes Jobs' jobs and starts
// each turn with Work.Start, many at once, sending each event's outputs as one report and the turn's end as the last. It extends each job's lease while
// the turn runs, again as soon as an extension is answered and at most once every ExtendEvery, and stops the turn when
// an extension or a report is refused or an answer carries a stop. Beside the turns it takes Jobs' actions, as many at once as
// come, since they hold no place, and carries out each with Work.Do within its time limit.
type Local struct {
	Jobs   Jobs
	Work   *Work
	Holder string
	// Places is how many runs it offers to work for at once; zero means 1.
	Places int
	// ExtendEvery is how often the lease of each job held is extended; zero means DefaultExtendEvery.
	ExtendEvery time.Duration
	// TakeRetry is how long it waits to take a job again after a take failed; zero means DefaultTakeRetry.
	TakeRetry time.Duration
	// ShutdownReportLimit is how long a turn's reports together, its end, and each action's answer may take once Run's
	// context ended, so one that cannot be delivered does not hold up the shutdown; zero means DefaultShutdownReportLimit.
	ShutdownReportLimit time.Duration
	// Logger receives the reports that could not be sent and the takes that failed; nil discards them.
	Logger *slog.Logger
	// Relay, when set, is started by Run and stopped once every turn ended, and each turn's MCP calls go through it.
	// When its Engine is set, Run sets Work.Origin to it, so repos not in Work.Clones are cloned with it as origin.
	Relay *Relay
	// Drain, once closed, makes Run announce Local draining: it goes on taking the jobs and actions Jobs give it, which
	// are only those of the runs holding its places, and returns once no run holds one and none of its turns and
	// actions is under way. Nil never drains.
	Drain <-chan struct{}
	// DrainPoll is how often a draining Local asks Jobs how many runs hold its places; zero means DefaultDrainPoll.
	DrainPoll time.Duration
}

// Run announces Local, then takes and runs jobs until ctx ends, then stops the turns still going and returns once each
// has sent its end, or failed to within twice ShutdownReportLimit. Once Drain closes it returns, as well, when its
// drain is over, or at once when Drain closes before the announcement was taken. Its error is only Jobs' failing to
// take the announcement; a failed take is logged and tried again after TakeRetry, since the engine goes on counting
// Local's places.
func (l *Local) Run(ctx context.Context) error {
	places := l.Places
	if places <= 0 {
		places = 1
	}
	if l.Relay != nil {
		if err := l.Relay.Start(ctx); err != nil {
			return err
		}
		defer l.Relay.Stop()
		if l.Relay.Engine != "" {
			l.Work.Origin = l.Relay.URL()
		}
	}
	announcement := l.Work.Announcement(places)
	announcement.Session = rand.Text()
	if announced, err := l.announce(ctx, announcement); err != nil || !announced {
		return err
	}
	var turns sync.WaitGroup
	defer turns.Wait()
	// busy counts the turns and actions under way, so a drain does not end while one still is.
	var busy busyCount
	takingCtx, stopTaking := context.WithCancel(ctx)
	var actions sync.WaitGroup
	actions.Go(func() { l.takeActions(ctx, takingCtx, &actions, &busy) })
	actions.Go(func() { l.drain(takingCtx, stopTaking, announcement, &busy) })
	defer func() {
		stopTaking()
		actions.Wait()
	}()
	for {
		jobID, req, ok, err := l.Jobs.TakeJob(takingCtx, l.holder())
		if err != nil {
			l.logger().Error("take a job; trying again", "err", err)
			if !wait(takingCtx, l.TakeRetry, DefaultTakeRetry) {
				return nil
			}
			continue
		}
		if !ok {
			return nil
		}
		if ctx.Err() != nil {
			// A turn started now would fail at once; left unreported, the engine fails the job's run when its lease ends.
			l.logger().Warn("a job came as the runner stopped; leaving it unstarted", "job", jobID, "work_item", req.Ref)
			return nil
		}
		busy.add(1)
		turns.Go(func() {
			defer busy.add(-1)
			l.run(ctx, jobID, req)
		})
	}
}

// announce sends Local's first announcement, a, unless Drain closes first: a runner told to stop before the engine
// heard of it offers it no places, and answers false without error. When Drain cancels the announcement under way, the
// engine may have taken it all the same, so it announces a draining within ShutdownReportLimit: once the engine took
// that, it answers true and Run serves what the engine holds for it as in any drain, and otherwise false.
func (l *Local) announce(ctx context.Context, a Announcement) (bool, error) {
	announceCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-l.Drain:
			cancel()
		case <-announceCtx.Done():
		}
	}()
	select {
	case <-l.Drain:
		return false, nil
	default:
	}
	err := l.Jobs.Announce(announceCtx, l.holder(), a)
	if err != nil && announceCtx.Err() != nil && ctx.Err() == nil {
		return l.announceDrainingAfterAnUnansweredAnnouncement(ctx, a), nil
	}
	if err != nil {
		return false, fmt.Errorf("announce runner %s: %w", l.holder(), err)
	}
	return true, nil
}

// announceDrainingAfterAnUnansweredAnnouncement announces a, draining, within ShutdownReportLimit, and reports
// whether the engine took it.
func (l *Local) announceDrainingAfterAnUnansweredAnnouncement(ctx context.Context, a Announcement) bool {
	limit := l.ShutdownReportLimit
	if limit <= 0 {
		limit = DefaultShutdownReportLimit
	}
	drainCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	a.Draining = true
	if err := l.Jobs.Announce(drainCtx, l.holder(), a); err != nil {
		l.logger().Info("stopped before the engine took the runner's announcement", "err", err)
		return false
	}
	return true
}

// drain waits for Drain to close, then announces a, draining, and ends the taking with stopTaking once Jobs answer
// that no run holds a place and busy is idle, asking every DrainPoll. It returns when takingCtx ends. A failed
// announcement or question is logged and tried again at the next poll.
func (l *Local) drain(takingCtx context.Context, stopTaking func(), a Announcement, busy *busyCount) {
	select {
	case <-l.Drain:
	case <-takingCtx.Done():
		return
	}
	a.Draining = true
	announced := false
	for {
		if !announced {
			if err := l.Jobs.Announce(takingCtx, l.holder(), a); err != nil {
				l.logger().Error("announce the runner draining; trying again", "err", err)
			} else {
				announced = true
				l.logger().Info("draining: the running agents finish, no new run starts")
			}
		}
		if announced && busy.idle() {
			held, err := l.Jobs.HeldPlaces(takingCtx, l.holder())
			switch {
			case err != nil:
				l.logger().Error("ask how many runs hold the runner's places; trying again", "err", err)
			case held == 0 && busy.idle():
				stopTaking()
				return
			}
		}
		if !wait(takingCtx, l.DrainPoll, DefaultDrainPoll) {
			return
		}
	}
}

// takeActions takes actions until takingCtx ends and carries out each in its own goroutine under ctx, counted in
// actions and busy. A failed take is logged and tried again after TakeRetry.
func (l *Local) takeActions(ctx, takingCtx context.Context, actions *sync.WaitGroup, busy *busyCount) {
	for {
		jobID, req, ok, err := l.Jobs.TakeAction(takingCtx, l.holder())
		if err != nil {
			l.logger().Error("take an action; trying again", "err", err)
			if !wait(takingCtx, l.TakeRetry, DefaultTakeRetry) {
				return
			}
			continue
		}
		if !ok {
			return
		}
		busy.add(1)
		actions.Go(func() {
			defer busy.add(-1)
			l.act(ctx, jobID, req)
		})
	}
}

// act carries out the action of job jobID within its time limit and answers it, the answer not cancelled with ctx but
// given ShutdownReportLimit once ctx ended; a refused answer is logged.
func (l *Local) act(ctx context.Context, jobID int64, req ActionRequest) {
	actCtx, cancel := ctx, context.CancelFunc(func() {})
	if req.TimeLimit > 0 {
		actCtx, cancel = context.WithTimeout(ctx, req.TimeLimit)
	}
	defer cancel()
	answer := l.Work.Do(actCtx, req)
	answerCtx, stopAnswer := l.pastShutdown(ctx)
	defer stopAnswer()
	if err := l.Jobs.AnswerAction(answerCtx, l.holder(), jobID, answer); err != nil {
		l.logger().Error("answer an action", "job", jobID, "action", req.Kind, "work_item", req.Ref, "err", err)
	}
}

func (l *Local) run(ctx context.Context, jobID int64, req TurnRequest) {
	turnCtx, stop := context.WithCancel(ctx)
	defer stop()
	log := l.logger().With("job", jobID, "work_item", req.Ref, "run", req.RunID)
	go l.extend(turnCtx, jobID, stop, log)
	s := &reports{jobs: l.Jobs, holder: l.holder(), jobID: jobID}
	var turn *Turn
	if l.Relay != nil && req.MCPURL != "" {
		local, unregister, err := l.Relay.Register(turnCtx, req.MCPURL, req.TimeLimit)
		if err != nil {
			turn = failedTurn(TurnEnd{StartFailure: fmt.Sprintf("Could not relay the MCP endpoint: %v", err)})
		} else {
			defer unregister()
			req.MCPURL = local
		}
	}
	if turn == nil {
		turn = l.Work.Start(turnCtx, req)
	}
	// The program's output is only read for process.DrainDelay after it exits, less than a slow report may take, so
	// its events are queued as they come rather than read once each report is answered.
	queue := &eventQueue{ready: make(chan struct{}, 1)}
	go queue.fill(turn.Events())
	// The reports share one ShutdownReportLimit, so many slow ones cannot hold up the shutdown; the end has its own.
	reportsCtx, stopReports := l.pastShutdown(ctx)
	defer stopReports()
	for {
		e, ok := queue.next()
		if !ok {
			break
		}
		var turnStop *TurnStop
		var err error
		for _, outputs := range reportBatches(e.Outputs) {
			var answered *TurnStop
			if answered, err = s.send(reportsCtx, report{outputs: outputs, session: e.Session}); err != nil {
				break
			}
			if answered != nil {
				turnStop = answered
			}
		}
		if err != nil {
			stop()
			// Before shutdown a report that failed was refused for good or failed beyond the client's retries.
			if errors.Is(err, factory.ErrJobRefused) || ctx.Err() == nil {
				log.Error("send a report; stopping the turn", "err", err)
				turn.End()
				return
			}
			log.Error("send a report at shutdown; still sending the turn's end", "err", err)
			break
		}
		if turnStop != nil {
			stop()
		}
	}
	end := turn.End()
	if _, err := l.send(ctx, s, report{end: &end}); err != nil {
		log.Error("send the turn's end", "err", err)
	}
}

// send sends r as the next of s's reports, not cancelled with ctx but given ShutdownReportLimit once ctx ended.
func (l *Local) send(ctx context.Context, s *reports, r report) (*TurnStop, error) {
	sendCtx, cancel := l.pastShutdown(ctx)
	defer cancel()
	return s.send(sendCtx, r)
}

// pastShutdown gives a context that is not cancelled with ctx but ends ShutdownReportLimit after ctx ended, so a call
// still made once Run's context ended cannot hold up the shutdown.
func (l *Local) pastShutdown(ctx context.Context) (context.Context, context.CancelFunc) {
	callCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	limit := l.ShutdownReportLimit
	if limit <= 0 {
		limit = DefaultShutdownReportLimit
	}
	stopLimit := context.AfterFunc(ctx, func() {
		t := time.NewTimer(limit)
		defer t.Stop()
		select {
		case <-t.C:
			cancel()
		case <-callCtx.Done():
		}
	})
	return callCtx, func() {
		stopLimit()
		cancel()
	}
}

// extend extends the lease of job jobID until ctx ends, starting the next extension once the last is answered but no
// sooner than ExtendEvery after the last started, so an extension that waits for a stop is always under way. It calls
// stop when an extension is refused or answers a stop. A failing extension is logged and tried again; the lease
// covers it.
func (l *Local) extend(ctx context.Context, jobID int64, stop func(), log *slog.Logger) {
	every := l.ExtendEvery
	if every <= 0 {
		every = DefaultExtendEvery
	}
	for {
		next := time.NewTimer(every)
		_, ok, turnStop, err := l.Jobs.ExtendJob(ctx, l.holder(), jobID)
		switch {
		case err != nil && ctx.Err() != nil:
			next.Stop()
			return
		case err != nil:
			log.Error("extend the job's lease", "err", err)
		case !ok:
			next.Stop()
			log.Error("the job's lease was not extended; stopping the turn")
			stop()
			return
		case turnStop != nil:
			next.Stop()
			stop()
			return
		}
		select {
		case <-ctx.Done():
			next.Stop()
			return
		case <-next.C:
		}
	}
}

// wait waits d, or fallback when d is zero, or answers false when ctx ends first.
func wait(ctx context.Context, d, fallback time.Duration) bool {
	if d <= 0 {
		d = fallback
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func (l *Local) holder() string {
	if l.Holder == "" {
		return DefaultHolder
	}
	return l.Holder
}

func (l *Local) logger() *slog.Logger {
	if l.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return l.Logger
}

// busyCount counts the turns and actions under way.
type busyCount struct {
	mu sync.Mutex
	n  int
}

func (b *busyCount) add(d int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.n += d
}

func (b *busyCount) idle() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.n == 0
}

// eventQueue holds a turn's events from fill until next takes them, without bound, in the order they came.
type eventQueue struct {
	mu     sync.Mutex
	events []Event
	closed bool
	// ready holds a token while events were added or the queue closed since next last looked.
	ready chan struct{}
}

func (q *eventQueue) fill(events <-chan Event) {
	for e := range events {
		q.mu.Lock()
		q.events = append(q.events, e)
		q.mu.Unlock()
		q.signal()
	}
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.signal()
}

func (q *eventQueue) signal() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// next waits for the next event, or answers false once events closed and every event was taken.
func (q *eventQueue) next() (Event, bool) {
	for {
		q.mu.Lock()
		if len(q.events) > 0 {
			e := q.events[0]
			q.events = q.events[1:]
			q.mu.Unlock()
			return e, true
		}
		closed := q.closed
		q.mu.Unlock()
		if closed {
			return Event{}, false
		}
		<-q.ready
	}
}

type report struct {
	outputs []Output
	session string
	end     *TurnEnd
}

// reports are the reports of one job sent so far, report n at n-1, kept to send again from the number a refusal
// names.
type reports struct {
	jobs   Jobs
	holder string
	jobID  int64
	sent   []report
}

// send sends r as the next report, first sending again from the number Jobs expects when it refuses one, and answers
// the turn's stop when an answer carried one. Refusals it gives up on answer an error errors.Is reports as
// factory.ErrJobRefused. A report the engine refused as a call, as one over its size limit, is replaced by the turn's
// end failing with that refusal, so the run fails with it at once; send then answers that refusal.
func (s *reports) send(ctx context.Context, r report) (*TurnStop, error) {
	s.sent = append(s.sent, r)
	last := int64(len(s.sent))
	var turnStop *TurnStop
	var callRefused error
	for number, refusals := last, 0; number <= last; {
		next := s.sent[number-1]
		stored, expected, answered, err := s.jobs.ReportJob(ctx, s.holder, s.jobID, number, next.outputs,
			next.session, next.end)
		if errors.Is(err, ErrCallRefused) && callRefused == nil {
			callRefused = fmt.Errorf("report %d of job %d: %w: %w", number, s.jobID, factory.ErrJobRefused, err)
			failure := fmt.Sprintf("The engine refused report %d of the turn: %v", number, err)
			s.sent = append(s.sent[:number-1], report{end: &TurnEnd{StartFailure: failure}})
			last = number
			continue
		}
		if err != nil {
			return turnStop, fmt.Errorf("report %d of job %d: %w", number, s.jobID, err)
		}
		if answered != nil {
			turnStop = answered
		}
		if stored || expected == 0 {
			number++
			refusals = 0
			continue
		}
		refusals++
		if expected < 1 || expected > number || refusals > maxRefusals {
			return turnStop, fmt.Errorf("report %d of job %d: %w, expecting %d", number, s.jobID, factory.ErrJobRefused,
				expected)
		}
		number = expected
	}
	return turnStop, callRefused
}

// maxReportText is how many bytes of text the outputs of one report hold, unless one output alone holds more. Escaped
// as JSON, text can grow sixfold, and the report must stay under the engine's body limit.
const maxReportText = 2 << 20

// reportBatches is outputs in order, split into batches of at most maxReportText bytes of text each.
func reportBatches(outputs []Output) [][]Output {
	var batches [][]Output
	start, size := 0, 0
	for i, o := range outputs {
		n := outputText(o)
		if i > start && size+n > maxReportText {
			batches = append(batches, outputs[start:i])
			start, size = i, 0
		}
		size += n
	}
	return append(batches, outputs[start:])
}

func outputText(o Output) int {
	n := len(o.Text)
	for _, c := range o.Tools {
		n += len(c.Input) + len(c.Output) + len(c.Arg) + len(c.Detail)
	}
	return n
}
