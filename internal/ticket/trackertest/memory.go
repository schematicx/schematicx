package trackertest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/ticket"
)

// Memory is a small tracker kept in memory, with tickets keyed repo#n. It cannot show a ticket in progress or create
// sub-tasks, though PutSubTask can give a ticket some.
type Memory struct {
	mu        sync.Mutex
	tickets   map[string]factory.Ticket
	startedBy map[string]map[string]string
	subTasks  map[string][]string
	comments  map[string][]string
}

// Put adds tk under its key, its start signals given by the logins in startedBy. A ticket in progress answers an
// error wrapping ticket.ErrUnsupported.
func (m *Memory) Put(tk factory.Ticket, startedBy map[string]string) error {
	if tk.State == factory.InProgress {
		return fmt.Errorf("put %s in progress: %w", tk.Key, ticket.ErrUnsupported)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.put(tk, startedBy)
	return nil
}

// PutSubTask adds tk as Put does and lists it as the last sub-task of the ticket with parentKey, failing when there is
// no such ticket.
func (m *Memory) PutSubTask(parentKey string, tk factory.Ticket) error {
	if tk.State == factory.InProgress {
		return fmt.Errorf("put %s in progress: %w", tk.Key, ticket.ErrUnsupported)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tickets[parentKey]; !ok {
		return fmt.Errorf("put a sub-task of ticket %s: no such ticket", parentKey)
	}
	m.put(tk, nil)
	m.subTasks[parentKey] = append(m.subTasks[parentKey], tk.Key)
	return nil
}

func (m *Memory) put(tk factory.Ticket, startedBy map[string]string) {
	if m.tickets == nil {
		m.tickets = map[string]factory.Ticket{}
		m.startedBy = map[string]map[string]string{}
		m.subTasks = map[string][]string{}
		m.comments = map[string][]string{}
	}
	tk.Labels = slices.Clone(tk.Labels)
	m.tickets[tk.Key] = tk
	m.startedBy[tk.Key] = clonedMap(startedBy)
}

// Started returns repo's tickets that are not done and carry signal, ordered by key.
func (m *Memory) Started(_ context.Context, repo, signal string) ([]factory.Ticket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var started []factory.Ticket
	for key, tk := range m.tickets {
		if strings.HasPrefix(key, repo+"#") && tk.State != factory.Done && slices.Contains(tk.Labels, signal) {
			tk.Labels = slices.Clone(tk.Labels)
			started = append(started, tk)
		}
	}
	slices.SortFunc(started, func(a, b factory.Ticket) int { return strings.Compare(a.Key, b.Key) })
	return started, nil
}

// Read returns the ticket with key, failing when there is none.
func (m *Memory) Read(_ context.Context, key string) (factory.Ticket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	tk, ok := m.tickets[key]
	if !ok {
		return factory.Ticket{}, fmt.Errorf("read ticket %s: no such ticket", key)
	}
	tk.Labels = slices.Clone(tk.Labels)
	return tk, nil
}

// StartedBy returns who gave each start signal of the ticket with key, failing when there is none.
func (m *Memory) StartedBy(_ context.Context, key string) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tickets[key]; !ok {
		return nil, fmt.Errorf("read who started ticket %s: no such ticket", key)
	}
	return clonedMap(m.startedBy[key]), nil
}

// SetState sets the ticket with key to change.State, failing when there is none. In progress answers an error wrapping
// ticket.ErrUnsupported and leaves the ticket as it was.
func (m *Memory) SetState(_ context.Context, key string, change ticket.StateChange) error {
	if change.State == factory.InProgress {
		return fmt.Errorf("set ticket %s in progress: %w", key, ticket.ErrUnsupported)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	tk, ok := m.tickets[key]
	if !ok {
		return fmt.Errorf("set the state of ticket %s: no such ticket", key)
	}
	tk.State = change.State
	m.tickets[key] = tk
	return nil
}

// Newest answers "": this tracker creates no sub-tasks.
func (m *Memory) Newest(context.Context, string) (string, error) { return "", nil }

// CreateSubTask answers an error wrapping ticket.ErrUnsupported: this tracker has no sub-tasks.
func (m *Memory) CreateSubTask(_ context.Context, parentKey string, _ ticket.NewSubTask) (factory.Ticket, error) {
	return factory.Ticket{}, fmt.Errorf("create a sub-task of ticket %s: %w", parentKey, ticket.ErrUnsupported)
}

// LinkSubTask answers an error wrapping ticket.ErrUnsupported: only PutSubTask gives a ticket sub-tasks.
func (m *Memory) LinkSubTask(_ context.Context, parentKey, key string, _ []string) error {
	return fmt.Errorf("link %s as a sub-task of ticket %s: %w", key, parentKey, ticket.ErrUnsupported)
}

// SubTasks answers the sub-tasks PutSubTask gave the ticket with parentKey in the order they were put, failing when
// there is no such ticket.
func (m *Memory) SubTasks(_ context.Context, parentKey string) ([]factory.Ticket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tickets[parentKey]; !ok {
		return nil, fmt.Errorf("list the sub-tasks of ticket %s: no such ticket", parentKey)
	}
	var subs []factory.Ticket
	for _, key := range m.subTasks[parentKey] {
		tk := m.tickets[key]
		tk.Labels = slices.Clone(tk.Labels)
		subs = append(subs, tk)
	}
	return subs, nil
}

// Blockers answers an error wrapping ticket.ErrUnsupported: this tracker keeps no blockers.
func (m *Memory) Blockers(_ context.Context, key string) ([]factory.Ticket, error) {
	return nil, fmt.Errorf("read the blockers of ticket %s: %w", key, ticket.ErrUnsupported)
}

// AddLabel puts label on the ticket with key, failing when there is none.
func (m *Memory) AddLabel(_ context.Context, key, label string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	tk, ok := m.tickets[key]
	if !ok {
		return fmt.Errorf("label ticket %s: no such ticket", key)
	}
	if !slices.Contains(tk.Labels, label) {
		tk.Labels = append(slices.Clone(tk.Labels), label)
		m.tickets[key] = tk
	}
	return nil
}

// List returns up to query.Limit of repo's tickets that query picks, newest first.
func (m *Memory) List(_ context.Context, repo string, query ticket.ListQuery) ([]factory.Ticket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var listed []factory.Ticket
	for key, tk := range m.tickets {
		if strings.HasPrefix(key, repo+"#") && query.States.Picks(tk.State) &&
			(query.Label == "" || slices.Contains(tk.Labels, query.Label)) {
			tk.Labels = slices.Clone(tk.Labels)
			listed = append(listed, tk)
		}
	}
	slices.SortFunc(listed, func(a, b factory.Ticket) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return listed[:min(len(listed), max(query.Limit, 0))], nil
}

// Comment keeps markdown as the latest comment on the ticket with key, failing when there is none.
func (m *Memory) Comment(_ context.Context, key, markdown string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tickets[key]; !ok {
		return fmt.Errorf("comment on ticket %s: no such ticket", key)
	}
	m.comments[key] = append(m.comments[key], markdown)
	return nil
}

// Comments answers the comments the ticket with key got, oldest first.
func (m *Memory) Comments(key string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.comments[key])
}

func clonedMap(m map[string]string) map[string]string {
	clone := make(map[string]string, len(m))
	for k, v := range m {
		clone[k] = v
	}
	return clone
}
