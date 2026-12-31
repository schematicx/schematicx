package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func writeGatewayYAML(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, GatewayFile), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLoadGateway_ReadsEverySettingWithTheIdentitiesInTheOrderWritten(t *testing.T) {
	// Given a gateway.yaml giving every setting, its identities written zeta before alpha
	dir := writeGatewayYAML(t, `engine: https://engine.example.com:8443
listen: 127.0.0.1:9000
token_env: FACTORY_TOKEN
repos: [acme/widgets, acme/gadgets]
may_merge: [acme/widgets]
identities:
  zeta: { token_env: ZETA_TOKEN }
  alpha: { token_env: ALPHA_TOKEN }
`)

	// When loading it
	got, err := LoadGateway(dir)
	// Then it holds every setting, and the identities' names in the order written
	if err != nil {
		t.Fatal(err)
	}
	want := Gateway{
		Engine: "https://engine.example.com:8443", Listen: "127.0.0.1:9000", TokenEnv: "FACTORY_TOKEN",
		Repos: []string{"acme/widgets", "acme/gadgets"}, MayMerge: []string{"acme/widgets"},
		Identities:    map[string]Identity{"zeta": {TokenEnv: "ZETA_TOKEN"}, "alpha": {TokenEnv: "ALPHA_TOKEN"}},
		IdentityOrder: []string{"zeta", "alpha"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("gateway settings (-want +got):\n%s", diff)
	}
}

func TestLoadGateway_FillsTheDefaultListenAndTokenEnv(t *testing.T) {
	// Given a gateway.yaml giving only the engine and one repo
	dir := writeGatewayYAML(t, "engine: http://127.0.0.1:7243\nrepos: [acme/widgets]\n")

	// When loading it
	got, err := LoadGateway(dir)
	// Then listen and token_env are the defaults, and it may merge nothing
	if err != nil {
		t.Fatal(err)
	}
	want := Gateway{
		Engine: "http://127.0.0.1:7243", Listen: DefaultGatewayListen, TokenEnv: DefaultGatewayTokenEnv,
		Repos: []string{"acme/widgets"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("gateway settings (-want +got):\n%s", diff)
	}
}

func TestLoadGateway_FailsNamingTheFileWhenItIsMissing(t *testing.T) {
	// Given a folder without gateway.yaml
	dir := t.TempDir()

	// When loading the gateway's settings from it
	_, err := LoadGateway(dir)

	// Then the error is fs.ErrNotExist and names the file
	if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), filepath.Join(dir, GatewayFile)) {
		t.Errorf("LoadGateway = %v, want fs.ErrNotExist naming %s", err, GatewayFile)
	}
}

func TestLoadGateway_RefusesWrongSettingsNamingWhatIsWrong(t *testing.T) {
	const base = "engine: http://127.0.0.1:7243\nrepos: [acme/widgets]\n"
	for _, tc := range []struct{ name, content, want string }{
		{"an unknown key", base + "definition: /srv/definition\n", "definition"},
		{"no engine", "repos: [acme/widgets]\n", "engine"},
		{"an engine that is no http address", "engine: ftp://engine\nrepos: [acme/widgets]\n", "engine"},
		{"an engine with a query", "engine: http://engine?x=1\nrepos: [acme/widgets]\n", "engine"},
		{"no repos", "engine: http://127.0.0.1:7243\n", "repos"},
		{"a repo that is no owner/repo", "engine: http://127.0.0.1:7243\nrepos: [widgets]\n", "widgets"},
		{"repos that are no list", "engine: http://127.0.0.1:7243\nrepos: acme/widgets\n", "repos"},
		{"a may_merge repo it does not serve", base + "may_merge: [acme/gadgets]\n", "acme/gadgets"},
		{"a main token_env kept for the program", base + "token_env: SCHEMATICX_TOKEN\n", "SCHEMATICX_TOKEN"},
		{
			"an identity with token_command", base + "identities:\n  altair: { token_command: [gh, auth, token] }\n",
			"token_command",
		},
		{"an identity without a token_env", base + "identities:\n  altair: {}\n", "altair"},
		{"an identity with a bad name", base + "identities:\n  \"al tair\": { token_env: A }\n", "al tair"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a gateway.yaml with tc.name
			dir := writeGatewayYAML(t, tc.content)

			// When loading it
			_, err := LoadGateway(dir)

			// Then it is refused naming what is wrong and the file
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), GatewayFile) {
				t.Errorf("LoadGateway = %v, want an error naming %q and %s", err, tc.want, GatewayFile)
			}
		})
	}
}

func TestLoadGateway_SaysKeysComeOnlyFromEnvironmentVariablesForATokenCommand(t *testing.T) {
	// Given a gateway.yaml whose identity altair has a token_command
	dir := writeGatewayYAML(t, "engine: http://127.0.0.1:7243\nrepos: [acme/widgets]\n"+
		"identities:\n  altair: { token_command: [gh, auth, token] }\n")

	// When loading it
	_, err := LoadGateway(dir)

	// Then the error says the gateway takes keys only from environment variables, through token_env
	if err == nil || !strings.Contains(err.Error(), "environment variable") || !strings.Contains(err.Error(), "token_env") {
		t.Errorf("LoadGateway = %v, want an error saying keys come only from environment variables (token_env)", err)
	}
}

func TestLoadGateway_ReadsTheJiraSiteAndTheVariableOfItsAccess(t *testing.T) {
	for _, tc := range []struct {
		name, block string
		want        *GatewayJira
	}{
		{"no jira block", "", nil},
		{
			"site and token_env", "jira:\n  site: https://acme.atlassian.net/\n  token_env: ACME_JIRA\n",
			&GatewayJira{Site: "https://acme.atlassian.net", TokenEnv: "ACME_JIRA"},
		},
		{
			"site alone", "jira:\n  site: https://acme.atlassian.net\n",
			&GatewayJira{Site: "https://acme.atlassian.net", TokenEnv: DefaultJiraTokenEnv},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a gateway.yaml with tc.block
			dir := writeGatewayYAML(t, "engine: http://127.0.0.1:7243\nrepos: [acme/widgets]\n"+tc.block)

			// When loading it
			got, err := LoadGateway(dir)
			// Then its Jira is tc.want
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tc.want, got.Jira); diff != "" {
				t.Errorf("jira (-want +got):\n%s", diff)
			}
		})
	}
}

func TestLoadGateway_RefusesAWrongJiraBlockNamingWhatIsWrong(t *testing.T) {
	const base = "engine: http://127.0.0.1:7243\nrepos: [acme/widgets]\n"
	for _, tc := range []struct{ name, content, want string }{
		{"no site", base + "jira:\n  token_env: ACME_JIRA\n", "site"},
		{"a site over http", base + "jira:\n  site: http://acme.atlassian.net\n", "https"},
		{"a site with a path", base + "jira:\n  site: https://acme.atlassian.net/jira\n", "path"},
		{
			"a token_env kept for the program", base + "jira:\n  site: https://a.atlassian.net\n  token_env: SCHEMATICX_J\n",
			"SCHEMATICX_J",
		},
		{
			"the GitHub token's token_env", base + "jira:\n  site: https://a.atlassian.net\n  token_env: GITHUB_TOKEN\n",
			"GITHUB_TOKEN",
		},
		{
			"the GitHub token's own token_env", base + "token_env: ACME_GITHUB\njira:\n  site: https://a.atlassian.net\n" +
				"  token_env: ACME_GITHUB\n", "ACME_GITHUB",
		},
		{
			"an identity's token_env", base + "identities:\n  altair: { token_env: ALTAIR_TOKEN }\njira:\n" +
				"  site: https://a.atlassian.net\n  token_env: ALTAIR_TOKEN\n", "ALTAIR_TOKEN is identity altair's",
		},
		{"an unknown key", base + "jira:\n  site: https://a.atlassian.net\n  projects: [ABC]\n", "projects"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a gateway.yaml with tc.name
			dir := writeGatewayYAML(t, tc.content)

			// When loading it
			_, err := LoadGateway(dir)

			// Then it is refused naming what is wrong and the file
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), GatewayFile) {
				t.Errorf("LoadGateway = %v, want an error naming %q and %s", err, tc.want, GatewayFile)
			}
		})
	}
}
