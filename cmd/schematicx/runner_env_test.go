package main

import (
	"net/url"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestHiddenFromAgents_HidesTheKeyUnderAnyNameAndOnlyVariablesThatNameTheEnginesAddress(t *testing.T) {
	tests := []struct {
		name    string
		engine  string
		environ []string
		want    []string
	}{
		{
			name:    "the key under a second name",
			engine:  "http://engine:8080",
			environ: []string{"RUNNER_SECRET=the-runners-key", "SHELL=/bin/sh"},
			want:    []string{"RUNNER_SECRET"},
		},
		{
			name:   "an engine without a port next to paths holding its name",
			engine: "http://engine",
			environ: []string{
				"HOME=/srv/engine", "PATH=/opt/engine/bin:/usr/bin", "NO_PROXY=engine.local,127.0.0.1",
				"ENGINE_URL=http://engine/api", "ENGINE_TOO=https://ENGINE",
			},
			want: []string{"ENGINE_URL", "ENGINE_TOO"},
		},
		{
			name:    "an engine with a port, named bare or in a URL",
			engine:  "http://10.0.0.5:8080",
			environ: []string{"A=10.0.0.5:8080", "B=x,10.0.0.5:8080,y", "C=http://10.0.0.5:8080/", "D=110.0.0.5:80800"},
			want:    []string{"A", "B", "C"},
		},
		{
			name:    "an engine without a port, named in a URL with a user and password",
			engine:  "https://engine.example",
			environ: []string{"ENGINE_URL=https://user:pw@engine.example", "HOME=/srv/engine.example"},
			want:    []string{"ENGINE_URL"},
		},
		{
			name:   "an engine without a port next to Git identities at its domain",
			engine: "https://example.org",
			environ: []string{
				"GIT_AUTHOR_EMAIL=bot@example.org", "GIT_COMMITTER_EMAIL=bot@example.org",
				"MAILTO=a@example.net,bot@example.org", "REMOTE=https://bot:pw@example.org/repo",
			},
			want: []string{"REMOTE"},
		},
		{
			name:   "an engine without a port given with a comma and a semicolon in its password",
			engine: "https://bot:p,w;x@acme.dev",
			environ: []string{
				"ENGINE_URL=https://bot:p,w;x@acme.dev", "SEMI=https://bot:p;w@acme.dev/x", "COMMA=https://bot:p,w@acme.dev",
			},
			want: []string{"ENGINE_URL", "SEMI", "COMMA"},
		},
		{
			name:   "an engine without a port named in a list by a URL with a semicolon in its password",
			engine: "https://example.com",
			environ: []string{
				"URLS=https://a.dev,https://bot:p;w@example.com", "SPACED=https://a.dev https://bot:p;w@example.com/x",
				"GIT_AUTHOR_EMAIL=bot@example.com",
			},
			want: []string{"URLS", "SPACED"},
		},
		{
			name:   "an engine without a port named in quotes or after a list's space by a URL with an odd password",
			engine: "https://example.net",
			environ: []string{
				`CFG={"url":"https://bot:p;w@example.net"}`, "SPACED=https://a.dev https://bot:p,w@example.net",
				"GIT_AUTHOR_EMAIL=bot@example.net",
			},
			want: []string{"CFG", "SPACED"},
		},
		{
			name:   "an engine without a port named in single quotes, parentheses or a semicolon list by an odd password",
			engine: "https://example.net",
			environ: []string{
				"CFG='https://bot:p;w@example.net'", "PAREN=(https://bot:p,w@example.net)",
				"LIST=https://a.dev;https://bot:p,w@example.net", "NAMED=url=https://bot:p,w@example.net",
				"GIT_AUTHOR_EMAIL=bot@example.net",
			},
			want: []string{"CFG", "PAREN", "LIST", "NAMED"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given the runner's key, the engine's address and an environment
			engine, err := url.Parse(tt.engine)
			if err != nil {
				t.Fatal(err)
			}

			// When choosing what to hide from the agents
			got := hiddenFromAgents(tt.environ, "the-runners-key", engine)

			// Then only the variables holding the key or naming the engine's address are hidden
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("hidden (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRunnerDir_MakesARelativeFolderAbsolute(t *testing.T) {
	tests := []struct {
		name, dir, env string
	}{
		{name: "from --dir", dir: "worker"},
		{name: "from the home variable", env: "worker"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a relative folder in the working directory
			t.Chdir(t.TempDir())
			t.Setenv(runnerHomeEnv, tt.env)
			want, err := filepath.Abs("worker")
			if err != nil {
				t.Fatal(err)
			}

			// When reading the runner's folder
			got, err := runnerDir(tt.dir)

			// Then it is the folder's absolute path
			if err != nil || got != want {
				t.Errorf("runnerDir = %q, %v; want %q", got, err, want)
			}
		})
	}
}

func TestRunnerDir_MakesTheDefaultFolderUnderARelativeHomeAbsolute(t *testing.T) {
	// Given no folder, no home variable for the runner, and a relative HOME
	t.Chdir(t.TempDir())
	t.Setenv(runnerHomeEnv, "")
	t.Setenv("HOME", "home")
	want, err := filepath.Abs(filepath.Join("home", ".schematicx-runner"))
	if err != nil {
		t.Fatal(err)
	}

	// When reading the runner's folder
	got, err := runnerDir("")

	// Then it is the default folder's absolute path
	if err != nil || got != want {
		t.Errorf("runnerDir = %q, %v; want %q", got, err, want)
	}
}

func TestGatewayURL_RefusesAnAddressWithAQueryOrAFragment(t *testing.T) {
	for _, raw := range []string{"http://gateway:7244?x=y", "http://gateway:7244/#top", "http://gateway:7244?"} {
		t.Run(raw, func(t *testing.T) {
			// Given a gateway address with a query or a fragment
			// When reading it as --gateway's value
			_, err := gatewayURL(raw)

			// Then it is refused
			if err == nil {
				t.Errorf("gatewayURL(%q) = nil error, want it refused", raw)
			}
		})
	}
}
