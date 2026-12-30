package gateway

import (
	"log/slog"
	"net/http"
	"strings"
)

// Endpoint is an entry of the gateway's list of endpoints, as its tests see it.
type Endpoint struct {
	Method, Path, Service    string
	Engine, Run, Git, Runner bool
}

// Endpoints are the gateway's list of endpoints.
func Endpoints() []Endpoint {
	var list []Endpoint
	for _, e := range (*Server)(nil).endpoints() {
		method, path, _ := strings.Cut(e.pattern, " ")
		list = append(list, Endpoint{
			Method: method, Path: path, Service: e.service,
			Engine: e.who.allows(byEngine), Run: e.who.allows(byRun), Git: e.who.allows(byRunGit),
			Runner: e.who.allows(byRunner),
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

// EngineAuthorization is the Authorization header that carries s's key, as the engine's client sends it.
func EngineAuthorization(s *Server) string { return "Bearer " + s.key }

// WaitingOnRestored is the number of g's requests waiting for the engine to renew a grant read at g's start.
func WaitingOnRestored(g *Copies) int { return g.grants.waitingOnRestored() }
