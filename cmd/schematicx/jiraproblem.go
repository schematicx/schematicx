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

// jiraAccountError is a failure to read the account of the gateway's Jira access, without which Jira is not polled.
type jiraAccountError struct{ err error }

func (e *jiraAccountError) Error() string { return e.err.Error() }
func (e *jiraAccountError) Unwrap() error { return e.err }

// jiraProblem names the tool and fix for an error from reading Jira through the gateway, whose access is in the
// variable tokenEnv, or nil when err is not about reaching Jira or its access.
func jiraProblem(tokenEnv string) func(error) *workitem.GitHubProblem {
	return func(err error) *workitem.GitHubProblem {
		var status *jira.StatusError
		var urlErr *url.Error
		var bodyErr *jira.BodyReadError
		var otherSite *gateway.OtherJiraSiteError
		var account *jiraAccountError
		switch {
		case errors.Is(err, gateway.ErrNoJira):
			return &workitem.GitHubProblem{
				Tool: config.GatewayFile,
				Fix:  "give the gateway's " + config.GatewayFile + " a jira block and restart the gateway",
			}
		case errors.As(err, &otherSite):
			return &workitem.GitHubProblem{
				Tool: config.GatewayFile,
				Fix: "name the same Jira site in config.yaml and the gateway's " + config.GatewayFile +
					" and restart both; the gateway reads " + otherSite.Site,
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
		case errors.As(err, &account):
			return &workitem.GitHubProblem{
				Tool: "Jira",
				Fix:  "check the Jira site in config.yaml and " + config.GatewayFile + "; it did not name the access's account",
			}
		}
		return nil
	}
}

// jiraListProblem names the fix for Jira answering the search of project with an error that jiraProblem names none for,
// such as a 400 or a 200 with errors in it, or nil when err is no answer of Jira's.
func jiraListProblem(project string, err error) *workitem.GitHubProblem {
	var status *jira.StatusError
	if !errors.As(err, &status) {
		return nil
	}
	return &workitem.GitHubProblem{
		Tool: "Jira project " + project,
		Fix: "check that the project is there and that the Jira access may read it; Jira answered its search with " +
			strconv.Itoa(status.Code) + " and an error, which the log holds",
	}
}
