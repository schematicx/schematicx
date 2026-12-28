package gateway_test

import (
	"io"
	"testing"
)

func TestGateway_RefusesARepositorySegmentThatIsNoGitHubNameBeforeReachingGitHub(t *testing.T) {
	for _, repo := range []string{
		"acme/widgets?per_page=1", "acme/widgets#top", "acme/..", "acme/.", "../widgets", "acme/wid%2Fgets",
		"acme/wid gets",
	} {
		t.Run(repo, func(t *testing.T) {
			// Given a gateway in front of a stand-in GitHub
			standin, requests := standIn(t, "ghp_secret_token_1234")
			client := throughGateway(t, githubClient(standin), io.Discard)

			// When reading pull request 5 of the repository
			_, err := client.PullRequest(t.Context(), repo, 5)

			// Then the gateway refuses it, and GitHub is never asked
			if err == nil || requests.Load() != 0 {
				t.Errorf("PullRequest = %v after %d requests to GitHub, want an error after none", err, requests.Load())
			}
		})
	}
}
