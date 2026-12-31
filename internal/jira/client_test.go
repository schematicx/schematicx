package jira_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/jira"
)

func TestClient_WaitsOutA429ForItsRetryAfterAndTriesAgain(t *testing.T) {
	// Given a Jira that answers the first read of myself 429 with Retry-After: 1, and the second with an account
	var mu sync.Mutex
	var asked []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		asked = append(asked, time.Now())
		first := len(asked) == 1
		mu.Unlock()
		if first {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		writeJSON(w, map[string]string{"accountId": "acc-1"})
	}))
	t.Cleanup(server.Close)
	client := jira.NewClient(server.URL, fakeAuthorization)

	// When reading the access's account
	got, err := client.Myself(t.Context())

	// Then it answers the account, asked twice with at least a second between the two
	if err != nil || got != "acc-1" {
		t.Fatalf("Myself = %q, %v; want acc-1", got, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 2 || asked[1].Sub(asked[0]) < time.Second {
		t.Errorf("asked at %v, want twice, a second apart", asked)
	}
}

func TestClient_StopsWaitingOutA429WhenItsContextEnds(t *testing.T) {
	// Given a Jira that answers every request 429 with Retry-After: 3
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(server.Close)
	client := jira.NewClient(server.URL, fakeAuthorization)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	// When reading the access's account within 100ms
	_, err := client.Myself(ctx)

	// Then it fails with the 429 and the context's end
	var status *jira.StatusError
	if !errors.As(err, &status) || status.Code != http.StatusTooManyRequests || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Myself = %v, want the 429 and context.DeadlineExceeded", err)
	}
}

func TestClient_KeepsLaterCallsFromJiraUntilA429sRetryAfterHasPassed(t *testing.T) {
	// Given a Jira that answered a call 429 with Retry-After: 60
	var asked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(server.Close)
	client := jira.NewClient(server.URL, fakeAuthorization)
	if _, err := client.Myself(t.Context()); err == nil {
		t.Fatal("the first call answered, want the 429")
	}

	// When making another call
	_, err := client.GetIssue(t.Context(), "ABC-1")

	// Then it fails with the same 429, and Jira was asked only once
	var status *jira.StatusError
	if !errors.As(err, &status) || status.Code != http.StatusTooManyRequests {
		t.Errorf("GetIssue = %v, want the 429", err)
	}
	if got := asked.Load(); got != 1 {
		t.Errorf("Jira was asked %d times, want 1", got)
	}
}

func TestClient_FailsWithATimeoutWhenJiraDoesNotAnswerInTime(t *testing.T) {
	// Given a Jira that never answers, and a client allowing 50ms per request
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	client := jira.NewClient(server.URL, fakeAuthorization)
	client.Timeout = 50 * time.Millisecond

	// When reading an issue
	_, err := client.GetIssue(t.Context(), "ABC-1")

	// Then it fails with a timeout, without the access in its text
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("GetIssue = %v, want an error wrapping context.DeadlineExceeded", err)
	}
	if err != nil && strings.Contains(err.Error(), fakeAuthorization) {
		t.Errorf("error %q holds the access", err)
	}
}

func TestClient_AnswersJirasErrorMessagesAsAnErrorWithoutTheAccess(t *testing.T) {
	tests := []struct {
		name string
		code int
		body string
		want string
	}{
		{
			name: "refused", code: http.StatusBadRequest,
			body: `{"errorMessages":["Bad access ` + fakeAuthorization + `"],"errors":{"jql":"not valid"}}`,
			want: `{"errorMessages":["Bad access [access left out]"],"errors":{"jql":"not valid"}}`,
		},
		{
			name: "200 with errors", code: http.StatusOK,
			body: `{"errorMessages":["The value 'ABC' does not exist for the field 'project'."]}`,
			want: `{"errorMessages":["The value 'ABC' does not exist for the field 'project'."]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a Jira answering a search tt.code with tt.body
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.code)
				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(server.Close)
			client := jira.NewClient(server.URL, fakeAuthorization)

			// When searching
			_, err := client.Search(t.Context(), `project = "ABC"`)

			// Then it fails with a *StatusError of tt.code holding Jira's messages, and no error text holds the access
			var status *jira.StatusError
			if !errors.As(err, &status) || status.Code != tt.code || status.Messages != tt.want {
				t.Fatalf("Search = %#v, want a *StatusError of %d with messages %s", err, tt.code, tt.want)
			}
			if strings.Contains(err.Error(), fakeAuthorization) {
				t.Errorf("error %q holds the access", err)
			}
		})
	}
}

func TestClient_SendsTheAccessAsBasicAuthorization(t *testing.T) {
	// Given a Jira that answers myself only to Basic and the access
	_, site := newFakeJira(t)

	// When reading the access's account
	got, err := jira.NewClient(site, fakeAuthorization).Myself(t.Context())

	// Then Jira answers it
	if err != nil || got != "factory-account" {
		t.Errorf("Myself = %q, %v; want factory-account", got, err)
	}
}

func TestClient_AnswersA429WithALongRetryAfterAtOnce(t *testing.T) {
	// Given a Jira that answers every request 429 with Retry-After: 60
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// When reading the access's account
	_, err := jira.NewClient(server.URL, fakeAuthorization).Myself(ctx)

	// Then it answers the 429 without waiting for ctx to end
	var status *jira.StatusError
	if !errors.As(err, &status) || status.Code != http.StatusTooManyRequests || errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Myself = %v, want the 429 before the context's end", err)
	}
}

func TestClient_AsksAJiraThatKeepsAnswering429WithoutAWaitThreeTimesASecondApart(t *testing.T) {
	// Given a Jira that answers every request 429 with Retry-After: 0
	var mu sync.Mutex
	var asked []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		asked = append(asked, time.Now())
		mu.Unlock()
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// When reading the access's account
	_, err := jira.NewClient(server.URL, fakeAuthorization).Myself(ctx)

	// Then it answers the 429 after three requests, each about a second after the one before
	var status *jira.StatusError
	if !errors.As(err, &status) || status.Code != http.StatusTooManyRequests {
		t.Errorf("Myself = %v, want the 429", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 3 || asked[2].Sub(asked[0]) < 1900*time.Millisecond {
		t.Errorf("asked at %v, want three times, a second apart", asked)
	}
}

func TestClient_KeepsToTheRetryAfterOfA429WhoseBodyBrokeOff(t *testing.T) {
	// Given a Jira whose 429 with Retry-After: 60 breaks off before the body it announced
	var asked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.Header().Set("Retry-After", "60")
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte("{"))
	}))
	t.Cleanup(server.Close)
	client := jira.NewClient(server.URL, fakeAuthorization)

	// When making two calls
	_, first := client.Myself(t.Context())
	_, second := client.Myself(t.Context())

	// Then both answer the 429, and Jira was asked only once
	for _, err := range []error{first, second} {
		var status *jira.StatusError
		if !errors.As(err, &status) || status.Code != http.StatusTooManyRequests {
			t.Errorf("Myself = %v, want the 429", err)
		}
	}
	if got := asked.Load(); got != 1 {
		t.Errorf("Jira was asked %d times, want 1", got)
	}
}

func TestClient_FollowsNoRedirectWithTheAccess(t *testing.T) {
	// Given a Jira that redirects to another address, which counts its requests
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		elsewhere.Add(1)
		writeJSON(w, map[string]string{"accountId": "acc-1"})
	}))
	t.Cleanup(other.Close)
	server := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	t.Cleanup(server.Close)

	// When reading the access's account
	_, err := jira.NewClient(server.URL, fakeAuthorization).Myself(t.Context())

	// Then it fails with the redirect's status, and the other address got no request
	var status *jira.StatusError
	if !errors.As(err, &status) || status.Code != http.StatusFound {
		t.Errorf("Myself = %v, want a *StatusError of 302", err)
	}
	if got := elsewhere.Load(); got != 0 {
		t.Errorf("the other address got %d requests, want none", got)
	}
}

func TestClient_KeepsToA429WhoseBodyIsHeldOpen(t *testing.T) {
	// Given a Jira that sends the headers of a 429 with Retry-After: 60 and holds its body open
	var asked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	client := jira.NewClient(server.URL, fakeAuthorization)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// When making two calls
	_, first := client.Myself(ctx)
	_, second := client.Myself(ctx)

	// Then both answer the 429 before the context's end, and Jira was asked only once
	for _, err := range []error{first, second} {
		var status *jira.StatusError
		if !errors.As(err, &status) || status.Code != http.StatusTooManyRequests {
			t.Errorf("Myself = %v, want the 429", err)
		}
	}
	if ctx.Err() != nil {
		t.Error("the calls waited for the 429's body until the context ended")
	}
	if got := asked.Load(); got != 1 {
		t.Errorf("Jira was asked %d times, want 1", got)
	}
}

func TestClient_KeepsToARetryAfterTooLargeForADuration(t *testing.T) {
	tests := []struct{ name, retryAfter string }{
		{"just above the longest duration", "9223372037"},
		{"above 64 bits", "99999999999999999999"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a Jira that answers every request 429 with that Retry-After
			var asked atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				asked.Add(1)
				w.Header().Set("Retry-After", tt.retryAfter)
				w.WriteHeader(http.StatusTooManyRequests)
			}))
			t.Cleanup(server.Close)

			// When reading the access's account
			_, err := jira.NewClient(server.URL, fakeAuthorization).Myself(t.Context())

			// Then it answers the 429, and Jira was asked only once
			var status *jira.StatusError
			if !errors.As(err, &status) || status.Code != http.StatusTooManyRequests {
				t.Errorf("Myself = %v, want the 429", err)
			}
			if got := asked.Load(); got != 1 {
				t.Errorf("Jira was asked %d times, want 1", got)
			}
		})
	}
}

func TestClient_TransitionsTellWhichMoveAsksForAFieldWithoutADefault(t *testing.T) {
	// Given ABC-1 to do, offered a move to in progress and one to done that asks for a resolution
	fake, site := newFakeJira(t)
	fake.put(wireIssue(t, factory.Ticket{Key: "ABC-1", State: factory.ToDo}), nil)
	fake.setWorkflow(map[string][]fakeTransition{toDoStatus.Name: {
		{id: "11", to: inProgressStatus}, {id: "31", to: doneStatus, required: true},
	}})

	// When reading its transitions
	got, err := jira.NewClient(site, fakeAuthorization).Transitions(t.Context(), "ABC-1")
	if err != nil {
		t.Fatal(err)
	}

	// Then both are answered with their target status, and only the one to done needs a field
	want := []jira.Transition{{ID: "11", To: inProgressStatus}, {ID: "31", To: doneStatus, NeedsField: true}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Transitions (-want +got):\n%s", diff)
	}
}

func TestClient_AnswersARefusedTransitionAsAStatusErrorWithJirasMessages(t *testing.T) {
	// Given ABC-1 to do, whose move to done asks for a resolution
	fake, site := newFakeJira(t)
	fake.put(wireIssue(t, factory.Ticket{Key: "ABC-1", State: factory.ToDo}), nil)
	fake.setWorkflow(map[string][]fakeTransition{toDoStatus.Name: {{id: "31", to: doneStatus, required: true}}})

	// When moving it by that transition alone
	err := jira.NewClient(site, fakeAuthorization).Transition(t.Context(), "ABC-1", "31")

	// Then it fails with a *StatusError of the POST's 400 holding Jira's message, and the POST reached Jira
	var status *jira.StatusError
	want := `{"errors":{"resolution":"Resolution is required."}}`
	if !errors.As(err, &status) || status.Method != http.MethodPost || status.Code != 400 || status.Messages != want {
		t.Errorf("Transition = %#v, want a *StatusError of POST's 400 with messages %s", err, want)
	}
	if diff := cmp.Diff([]string{"ABC-1 31"}, fake.moved()); diff != "" {
		t.Errorf("moves (-want +got):\n%s", diff)
	}
}
