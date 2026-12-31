package main

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/jira"
	"github.com/schematicx/schematicx/internal/workitem"
)

// jiraProblem names the tool and fix for an error from reading Jira through the gateway, whose access is in the
// variable tokenEnv, or nil when err is not about reaching Jira or its access.
func jiraProblem(tokenEnv string) func(error) *workitem.GitHubProblem {
	return func(err error) *workitem.GitHubProblem {
		var status *jira.StatusError
		var urlErr *url.Error
		var bodyErr *jira.BodyReadError
		switch {
		case errors.Is(err, gateway.ErrNoJira):
			return &workitem.GitHubProblem{
				Tool: config.GatewayFile,
				Fix:  "give the gateway's " + config.GatewayFile + " a jira block and restart the gateway",
			}
		case errors.As(err, &status) && (status.Code == http.StatusUnauthorized || status.Code == http.StatusForbidden):
			return &workitem.GitHubProblem{
				Tool: tokenEnv,
				Fix:  "set " + tokenEnv + " in the gateway's environment to a valid Jira access and restart the gateway",
			}
		case errors.As(err, &status) && (status.Code == http.StatusTooManyRequests || status.Code >= 500):
			return &workitem.GitHubProblem{
				Tool: "Jira",
				Fix:  "wait for Jira to answer again; it answered " + strconv.Itoa(status.Code) + " " + http.StatusText(status.Code),
			}
		case errors.As(err, &urlErr), errors.As(err, &bodyErr):
			return &workitem.GitHubProblem{Tool: "Jira", Fix: "check the gateway's network connection to Jira"}
		}
		return nil
	}
}
