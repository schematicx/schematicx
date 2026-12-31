package gateway

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/schematicx/schematicx/internal/gatewayjobs"
)

// Endpoint is an entry of the gateway's list of endpoints, as its tests see it.
type Endpoint struct {
	Method, Path, Service            string
	Engine, Run, Git, Runner, Reader bool
}

// Endpoints are the gateway's list of endpoints.
func Endpoints() []Endpoint {
	var list []Endpoint
	for _, e := range (*Server)(nil).endpoints() {
		method, path, _ := strings.Cut(e.pattern, " ")
		list = append(list, Endpoint{
			Method: method, Path: path, Service: e.service,
			Engine: e.who.allows(byEngine), Run: e.who.allows(byRun), Git: e.who.allows(byRunGit),
			Runner: e.who.allows(byRunner), Reader: e.who.allows(byReader),
		})
	}
	return list
}

// NewServerListing is a gateway answering only list, each endpoint with 204.
func NewServerListing(list []Endpoint) (*Server, error) {
	return newServerOf(nil, nil, slog.New(slog.DiscardHandler), func(*Server) []endpoint {
		var endpoints []endpoint
		for _, e := range list {
			var w who
			if e.Engine {
				w |= byEngine
			}
			if e.Run {
				w |= byRun
			}
			if e.Git {
				w |= byRunGit
			}
			if e.Runner {
				w |= byRunner
			}
			endpoints = append(endpoints, endpoint{
				pattern: e.Method + " " + e.Path, service: e.Service, who: w,
				handle: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
			})
		}
		return endpoints
	})
}

// ServerOf is a gateway with no GitHub client serving copies under GitPrefix.
func ServerOf(copies *Copies) *Server {
	s, err := newServer(nil, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		panic(err)
	}
	s.copies = copies
	return s
}

// EngineAuthorization is the Authorization header that carries s's key, as the engine's client sends it in each job.
func EngineAuthorization(s *Server) string { return "Bearer " + s.key }

// Through is c sending its calls through what wrap makes of its board of jobs.
func Through(c *Client, wrap func(jobs http.RoundTripper) http.RoundTripper) *Client {
	through := *c
	through.jobs = wrap(c.jobs)
	return &through
}

// KeylessClient is a client of a gateway that holds none of its keys, sending its calls on jobs.
func KeylessClient(jobs http.RoundTripper) *Client { return &Client{jobs: jobs} }

// ServeJob is the answer s gives the job of method to path with header, as Pull would carry it out.
func ServeJob(s *Server, method, path string, header http.Header) gatewayjobs.Answer {
	return s.serveJob(context.Background(), gatewayjobs.Job{Method: method, Path: path, Header: header})
}

// WaitingOnRestored is the number of g's requests waiting for the engine to renew a grant read at g's start.
func WaitingOnRestored(g *Copies) int { return g.grants.waitingOnRestored() }

// NewServerPanicking is a gateway whose one endpoint, GET /gateway/v1/panic for the engine, panics.
func NewServerPanicking() (*Server, error) {
	return newServerOf(nil, nil, slog.New(slog.DiscardHandler), func(*Server) []endpoint {
		return []endpoint{{
			pattern: "GET /gateway/v1/panic", who: byEngine,
			handle: func(http.ResponseWriter, *http.Request) { panic("a handler's bug") },
		}}
	})
}

// EngineJob is job id, a request of method and path carrying s's key, as the engine's client sends it.
func EngineJob(s *Server, id int64, method, path string) gatewayjobs.Job {
	return gatewayjobs.Job{ID: id, Method: method, Path: path, Header: http.Header{"Authorization": {"Bearer " + s.key}}}
}
