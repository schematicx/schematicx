package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestLoad_ReadsBackWhatWriteWrote(t *testing.T) {
	// Given a config written to a file
	path := filepath.Join(t.TempDir(), "config.yaml")
	want := Config{
		Repos:           []Repo{{Path: "/srv/widgets", GitHub: "acme/widgets"}},
		Definition:      "/srv/home/definition",
		Listen:          "127.0.0.1:5000",
		SessionIdleDays: 30,
		MaxWorking:      3,
		ScheduleZone:    "Europe/Stockholm",
	}
	if err := Write(path, want); err != nil {
		t.Fatalf("write: %v", err)
	}

	// When loading it
	got, err := Load(path)
	// Then it holds the same values
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("config (-want +got):\n%s", diff)
	}
}

func TestWrite_LeavesNoFileBehindWhenItCannotPutTheConfigInPlace(t *testing.T) {
	// Given a folder where a non-empty directory stands at the config's path
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.MkdirAll(filepath.Join(path, "taken"), 0o755); err != nil {
		t.Fatal(err)
	}

	// When writing the config there
	err := Write(path, Config{Definition: "/srv/home/definition"})

	// Then it fails and the folder holds only that directory
	if err == nil {
		t.Fatal("write succeeded; want an error")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "config.yaml" {
		t.Errorf("folder holds %v; want only config.yaml", entries)
	}
}

func TestWrite_ReplacesAnExistingConfig(t *testing.T) {
	// Given a config file that is already there
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := Write(path, Config{Definition: "/old", SessionIdleDays: 90, MaxWorking: 2}); err != nil {
		t.Fatal(err)
	}

	// When writing a new config over it
	writeErr := Write(path, Config{Definition: "/new", SessionIdleDays: 90, MaxWorking: 2})

	// Then the file holds the new config
	if writeErr != nil {
		t.Fatalf("write: %v", writeErr)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Definition != "/new" {
		t.Errorf("definition = %q, want /new", got.Definition)
	}
}

func TestLoad_FillsTheDefaultsForMissingListenIdleDaysAndMaxWorking(t *testing.T) {
	// Given a config file without listen, session_idle_days, max_working or schedule_zone
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("definition: /srv/home/definition\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)
	// Then listen, session_idle_days, max_working and schedule_zone are the defaults
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	want := Config{
		Definition: "/srv/home/definition", Listen: "127.0.0.1:7243", SessionIdleDays: 90, MaxWorking: 2, ScheduleZone: "UTC",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("config (-want +got):\n%s", diff)
	}
}

func TestLoad_KeepsTheListenAddressTheFileSets(t *testing.T) {
	// Given a config file that sets listen to a port other than the default
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("listen: 127.0.0.1:4600\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)
	// Then listen is the address the file sets
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Listen != "127.0.0.1:4600" {
		t.Errorf("listen = %q, want 127.0.0.1:4600", got.Listen)
	}
}

func TestLoad_RejectsAnUnknownKeyNamingTheFile(t *testing.T) {
	// Given a config file with a misspelled key
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("lisen: 127.0.0.1:1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	_, err := Load(path)

	// Then it fails naming the file
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("load error = %v, want one naming %s", err, path)
	}
}

func TestLoad_FillsSessionIdleDaysByListenAddress(t *testing.T) {
	tests := []struct {
		name       string
		yaml       string
		wantListen string
		wantDays   int
	}{
		{"default listen without idle days", "definition: /d\n", "127.0.0.1:7243", 90},
		{"other listen without idle days", "listen: 0.0.0.0:4600\n", "0.0.0.0:4600", 7},
		{"other listen with idle days", "listen: 0.0.0.0:4600\nsession_idle_days: 30\n", "0.0.0.0:4600", 30},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a config file with that content
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(tt.yaml), 0o600); err != nil {
				t.Fatal(err)
			}

			// When loading it
			got, err := Load(path)
			// Then listen and session_idle_days are the expected values
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if got.Listen != tt.wantListen || got.SessionIdleDays != tt.wantDays {
				t.Errorf("listen, days = %q, %d; want %q, %d", got.Listen, got.SessionIdleDays, tt.wantListen, tt.wantDays)
			}
		})
	}
}

func TestLoad_RejectsASessionIdleDaysThatIsNotAWholeNumberOfAtLeastOne(t *testing.T) {
	for _, value := range []string{"0", "-1", "1.5", `"ten"`, `"10"`} {
		t.Run(value, func(t *testing.T) {
			// Given a config file with that session_idle_days
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte("session_idle_days: "+value+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			// When loading it
			_, err := Load(path)

			// Then it fails naming session_idle_days
			if err == nil || !strings.Contains(err.Error(), "session_idle_days") {
				t.Errorf("load error = %v, want one naming session_idle_days", err)
			}
		})
	}
}

func TestLoad_RejectsAMaxWorkingThatIsNotAWholeNumberOfAtLeastOne(t *testing.T) {
	for _, value := range []string{"0", "-1", "1.5", "two", `"2"`} {
		t.Run(value, func(t *testing.T) {
			// Given a config file with that max_working
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte("max_working: "+value+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			// When loading it
			_, err := Load(path)

			// Then it fails naming max_working
			if err == nil || !strings.Contains(err.Error(), "max_working") {
				t.Errorf("load error = %v, want one naming max_working", err)
			}
		})
	}
}

func TestLoad_ReadsAMaxWorkingOfOne(t *testing.T) {
	// Given a config file with max_working 1
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("max_working: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)
	// Then max_working is 1
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.MaxWorking != 1 {
		t.Errorf("max_working = %d, want 1", got.MaxWorking)
	}
}

func TestLoad_ReadsTheDesignHosts(t *testing.T) {
	// Given a config file listing two design hosts
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := "design_hosts: [figma.example.com, assets.example.org]\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)
	// Then it holds both hosts in order
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if diff := cmp.Diff([]string{"figma.example.com", "assets.example.org"}, got.DesignHosts); diff != "" {
		t.Errorf("design hosts (-want +got):\n%s", diff)
	}
}

func TestLoad_ReadsTheCodexCommand(t *testing.T) {
	// Given a config file naming a codex command
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("codex_command: /opt/codex/bin/codex\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)
	// Then it holds the command
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.CodexCommand != "/opt/codex/bin/codex" {
		t.Errorf("codex command = %q, want /opt/codex/bin/codex", got.CodexCommand)
	}
}

func TestLoad_ReadsTheTrustedLogins(t *testing.T) {
	// Given a config file listing two trusted logins
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("trusted_logins: [alice, Bob]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)
	// Then it holds both logins in order, as written
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if diff := cmp.Diff([]string{"alice", "Bob"}, got.TrustedLogins); diff != "" {
		t.Errorf("trusted logins (-want +got):\n%s", diff)
	}
}

func TestLoad_ReadsNoTrustedLoginsWhenTheKeyIsMissing(t *testing.T) {
	// Given a config file without trusted_logins
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("listen: 127.0.0.1:4600\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)
	// Then the list is empty
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(got.TrustedLogins) != 0 {
		t.Errorf("trusted logins = %q, want none", got.TrustedLogins)
	}
}

func TestLoad_ReadsTheReposTheFactoryMayMerge(t *testing.T) {
	// Given a config file listing two repositories under may_merge
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("may_merge: [acme/widgets, Acme/Gadgets]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)
	// Then it holds both repositories in order, as written
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if diff := cmp.Diff([]string{"acme/widgets", "Acme/Gadgets"}, got.MayMerge); diff != "" {
		t.Errorf("may_merge (-want +got):\n%s", diff)
	}
}

func TestLoad_LetsTheFactoryMergeNoRepoWhenMayMergeIsMissing(t *testing.T) {
	// Given a config file without may_merge
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("listen: 127.0.0.1:4600\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)
	// Then no repository may be merged
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(got.MayMerge) != 0 {
		t.Errorf("may_merge = %q, want none", got.MayMerge)
	}
}

func TestLoad_RejectsAMayMergeThatIsNotAListOfStrings(t *testing.T) {
	cases := map[string]string{
		"scalar":      "may_merge: acme/widgets\n",
		"map":         "may_merge: {acme/widgets: true}\n",
		"nested list": "may_merge: [[acme/widgets]]\n",
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			// Given a config file whose may_merge is not a list of strings
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}

			// When loading it
			_, err := Load(path)

			// Then it fails naming the key
			if err == nil || !strings.Contains(err.Error(), "may_merge") {
				t.Errorf("load error = %v, want one naming may_merge", err)
			}
		})
	}
}

func TestLoad_RejectsTrustedLoginsThatAreNotAListOfStrings(t *testing.T) {
	cases := map[string]string{
		"scalar":      "trusted_logins: alice\n",
		"map":         "trusted_logins: {alice: true}\n",
		"nested list": "trusted_logins: [[alice]]\n",
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			// Given a config file whose trusted_logins is not a list of strings
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}

			// When loading it
			_, err := Load(path)

			// Then it fails naming the key
			if err == nil || !strings.Contains(err.Error(), "trusted_logins") {
				t.Errorf("load error = %v, want one naming trusted_logins", err)
			}
		})
	}
}

func TestWrite_LeavesOutTrustedLoginsWhenThereAreNone(t *testing.T) {
	// Given a config without trusted logins
	path := filepath.Join(t.TempDir(), "config.yaml")
	c := Config{Definition: "definition", Listen: DefaultListen, SessionIdleDays: 90, MaxWorking: 2}

	// When writing it
	if err := Write(path, c); err != nil {
		t.Fatal(err)
	}

	// Then the file has no trusted_logins key
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "trusted_logins") {
		t.Errorf("config.yaml = %q, want no trusted_logins key", data)
	}
}

func TestLoad_RejectsAMisspelledDesignHostsKey(t *testing.T) {
	// Given a config file with design_host instead of design_hosts
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("design_host: [figma.example.com]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	_, err := Load(path)

	// Then it fails naming the key
	if err == nil || !strings.Contains(err.Error(), "design_host") {
		t.Errorf("load error = %v, want one naming design_host", err)
	}
}

func TestLoad_ReadsTheScheduleZone(t *testing.T) {
	// Given a config file with schedule_zone Europe/Stockholm
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("definition: /d\nschedule_zone: Europe/Stockholm\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)
	// Then its schedule location is Stockholm
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.ScheduleZone != "Europe/Stockholm" || got.ScheduleLocation().String() != "Europe/Stockholm" {
		t.Errorf("schedule zone = %q (%v), want Europe/Stockholm", got.ScheduleZone, got.ScheduleLocation())
	}
}

func TestLoad_RejectsAnUnknownScheduleZoneNamingTheKey(t *testing.T) {
	// Given a config file with schedule_zone Mars/Base
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("definition: /d\nschedule_zone: Mars/Base\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	_, err := Load(path)

	// Then it fails naming schedule_zone
	if err == nil || !strings.Contains(err.Error(), "schedule_zone") {
		t.Errorf("load error = %v, want one naming schedule_zone", err)
	}
}

func TestLoad_ReadsTheIdentities(t *testing.T) {
	// Given a config file naming an identity by its token variable
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := "identities:\n  altair:\n    token_env: ALTAIR_GITHUB_TOKEN\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)
	// Then it holds the identity with its variable
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	want := map[string]Identity{"altair": {TokenEnv: "ALTAIR_GITHUB_TOKEN"}}
	if diff := cmp.Diff(want, got.Identities); diff != "" {
		t.Errorf("identities (-want +got):\n%s", diff)
	}
}

func TestLoad_ReadsNoIdentitiesWhenTheKeyIsMissing(t *testing.T) {
	// Given a config file without identities
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("definition: /srv/home/definition\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)
	// Then it holds no identities
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Identities != nil {
		t.Errorf("identities = %v, want none", got.Identities)
	}
}

func TestLoad_RejectsAnIdentityNameWithACharacterOtherThanLettersDigitsDashUnderscoreOrDot(t *testing.T) {
	for _, name := range []string{`" altair "`, `" "`, `""`, `"al\ntair"`, `"al\rtair"`, `"al\0tair"`, `"al tair"`, `"al/tair"`} {
		t.Run(name, func(t *testing.T) {
			// Given a config file whose identity is named name
			path := filepath.Join(t.TempDir(), "config.yaml")
			content := "identities:\n  " + name + ":\n    token_env: ALTAIR_GITHUB_TOKEN\n"
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}

			// When loading it
			_, err := Load(path)

			// Then it fails naming the characters a name may hold
			if err == nil || !strings.Contains(err.Error(), "only letters, digits") {
				t.Errorf("load error = %v, want one about the characters a name may hold", err)
			}
		})
	}
}

func TestLoad_AcceptsAnIdentityNameOfLettersDigitsDashUnderscoreAndDot(t *testing.T) {
	// Given a config file whose identity is named with every kind of character a name may hold
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := "identities:\n  Al-tair_2.bot:\n    token_env: ALTAIR_GITHUB_TOKEN\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)

	// Then it holds that identity
	if _, ok := got.Identities["Al-tair_2.bot"]; err != nil || !ok {
		t.Errorf("load = %v, %v; want the identity Al-tair_2.bot", got.Identities, err)
	}
}

func TestLoad_RejectsAnIdentityThatIsNotOneUsableTokenSource(t *testing.T) {
	cases := []struct {
		name     string
		identity string
		want     string
	}{
		{"both", "token_env: ALTAIR_GITHUB_TOKEN\n    token_command: [vault, read, altair]", "both token_env and token_command"},
		{"neither", "{}", "neither token_env nor token_command"},
		{"an empty command", "token_command: []", "token_command is an empty list"},
		{"the program's own variable", "token_env: SCHEMATICX_ALTAIR", "starts with SCHEMATICX_"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given a config file whose identity altair has the case's settings
			path := filepath.Join(t.TempDir(), "config.yaml")
			content := "identities:\n  altair:\n    " + c.identity + "\n"
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}

			// When loading it
			_, err := Load(path)

			// Then it fails naming the identity and the reason
			if err == nil || !strings.Contains(err.Error(), "altair") || !strings.Contains(err.Error(), c.want) {
				t.Errorf("load error = %v, want one naming altair and %q", err, c.want)
			}
		})
	}
}

func TestLoad_RejectsAMisspeltIdentityKey(t *testing.T) {
	// Given a config file whose identity has token_envv instead of token_env
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := "identities:\n  altair:\n    token_envv: ALTAIR_GITHUB_TOKEN\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	_, err := Load(path)

	// Then it fails naming the key
	if err == nil || !strings.Contains(err.Error(), "token_envv") {
		t.Errorf("load error = %v, want one naming token_envv", err)
	}
}

func TestLoad_ReadsTheOutsideReviewers(t *testing.T) {
	// Given a config file naming coderabbit as an outside reviewer by its login
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := "outside_reviewers:\n  coderabbit: coderabbitai[bot]\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)
	// Then it holds coderabbit with its login
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	want := map[string]string{"coderabbit": "coderabbitai[bot]"}
	if diff := cmp.Diff(want, got.OutsideReviewers); diff != "" {
		t.Errorf("outside reviewers (-want +got):\n%s", diff)
	}
}

func TestLoad_RejectsABadOutsideReviewer(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    []string
	}{
		{"an empty login", "outside_reviewers:\n  coderabbit: \"\"\n", []string{"coderabbit", "login"}},
		{
			"a name that is also an identity",
			"identities:\n  vega:\n    token_env: VEGA_TOKEN\noutside_reviewers:\n  vega: vega-bot\n",
			[]string{"vega", "identities", "outside_reviewers"},
		},
		{"person as an outside reviewer", "outside_reviewers:\n  person: someone\n", []string{"person", "outside_reviewers"}},
		{"person as an identity", "identities:\n  person:\n    token_env: PERSON_TOKEN\n", []string{"person", "identities"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given a config file with the case's names
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(c.content), 0o600); err != nil {
				t.Fatal(err)
			}

			// When loading it
			_, err := Load(path)

			// Then it fails naming the name and the keys
			for _, want := range c.want {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("load error = %v, want one naming %q", err, want)
				}
			}
		})
	}
}

func TestLoad_KeepsTheOrderIdentitiesAndOutsideReviewersAreWrittenIn(t *testing.T) {
	// Given a config file whose identities and outside reviewers are written out of alphabetical order
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := "identities:\n  vega:\n    token_env: VEGA_TOKEN\n  altair:\n    token_env: ALTAIR_TOKEN\n" +
		"  mira:\n    token_env: MIRA_TOKEN\n" +
		"outside_reviewers:\n  greptile: greptile-apps[bot]\n  coderabbit: coderabbitai[bot]\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)
	// Then the names of each are in the order written
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if diff := cmp.Diff([]string{"vega", "altair", "mira"}, got.IdentityOrder); diff != "" {
		t.Errorf("identity order (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"greptile", "coderabbit"}, got.OutsideReviewerOrder); diff != "" {
		t.Errorf("outside reviewer order (-want +got):\n%s", diff)
	}
}

func TestLoad_ReadsTheMCPServers(t *testing.T) {
	// Given a config file naming aws by its command and variables and sentry by its address and token variable
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := "mcp_servers:\n" +
		"  aws:\n    command: [uvx, awslabs.aws-api-mcp-server]\n    env: [AWS_PROFILE, AWS_REGION]\n" +
		"  sentry:\n    url: https://mcp.sentry.dev/mcp\n    token_env: SENTRY_TOKEN\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)
	// Then it holds both servers as written
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	want := map[string]MCPServer{
		"aws":    {Command: []string{"uvx", "awslabs.aws-api-mcp-server"}, Env: []string{"AWS_PROFILE", "AWS_REGION"}},
		"sentry": {URL: "https://mcp.sentry.dev/mcp", TokenEnv: "SENTRY_TOKEN"},
	}
	if diff := cmp.Diff(want, got.MCPServers); diff != "" {
		t.Errorf("mcp servers (-want +got):\n%s", diff)
	}
}

func TestLoad_ReadsBackTheMCPServersWriteWrote(t *testing.T) {
	// Given a config with an MCP server written to a file
	path := filepath.Join(t.TempDir(), "config.yaml")
	want := map[string]MCPServer{"aws": {Command: []string{"uvx", "aws"}, Env: []string{"AWS_PROFILE"}}}
	if err := Write(path, Config{Definition: "/d", SessionIdleDays: 90, MaxWorking: 2, MCPServers: want}); err != nil {
		t.Fatalf("write: %v", err)
	}

	// When loading it
	got, err := Load(path)
	// Then it holds the same server
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if diff := cmp.Diff(want, got.MCPServers); diff != "" {
		t.Errorf("mcp servers (-want +got):\n%s", diff)
	}
}

func TestLoad_RejectsAnMCPServerThatIsNotOneWayToReachIt(t *testing.T) {
	cases := []struct {
		name   string
		server string
		want   string
	}{
		{"both", "aws:\n    command: [uvx, aws]\n    url: https://aws.example.com/mcp", "both command and url"},
		{"neither", "aws: {}", "neither command nor url"},
		{"an empty command", "aws:\n    command: []", "command is an empty list"},
		{"env beside url", "aws:\n    url: https://aws.example.com/mcp\n    env: [AWS_PROFILE]", "env"},
		{"token_env beside command", "aws:\n    command: [uvx, aws]\n    token_env: AWS_TOKEN", "token_env"},
		{"a slash in the name", "aws/prod:\n    command: [uvx, aws]", "letters, digits and hyphens"},
		{"an underscore in the name", "aws_prod:\n    command: [uvx, aws]", "letters, digits and hyphens"},
		{"a variable every program gets in env", "aws:\n    command: [uvx, aws]\n    env: [PATH, AWS_PROFILE]", "PATH"},
		{
			"a variable every program gets in token_env", "aws:\n    url: https://aws.example.com/mcp\n    token_env: HOME",
			"HOME",
		},
		{"a token over plain http", "aws:\n    url: http://aws.example.com/mcp\n    token_env: AWS_TOKEN", "https"},
		{
			"a token over plain http to LOCALHOST, which goes through a proxy",
			"aws:\n    url: http://LOCALHOST:8931/mcp\n    token_env: AWS_TOKEN", "https",
		},
		{"a url that is not http", "aws:\n    url: ftp://aws.example.com/mcp", "http or https"},
		{"a user in the url", "aws:\n    url: https://u@aws.example.com/mcp", "token_env"},
		{"a # part in the url", "aws:\n    url: https://aws.example.com/mcp#y", "# part"},
		{"an empty # part in the url", "aws:\n    url: https://aws.example.com/mcp#", "# part"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given a config file whose MCP server has the case's settings
			path := filepath.Join(t.TempDir(), "config.yaml")
			content := "mcp_servers:\n  " + c.server + "\n"
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}

			// When loading it
			_, err := Load(path)

			// Then it fails naming the server and the reason
			if err == nil || !strings.Contains(err.Error(), "mcp server aws") || !strings.Contains(err.Error(), c.want) {
				t.Errorf("load error = %v, want one naming mcp server aws and %q", err, c.want)
			}
		})
	}
}

func TestLoad_RejectsAnMCPServerNamingAnIdentitysTokenVariable(t *testing.T) {
	cases := []struct{ name, server string }{
		{"in env", "x:\n    command: [prog]\n    env: [ALTAIR_GITHUB_TOKEN]"},
		{"as token_env", "x:\n    url: https://mcp.example.com\n    token_env: ALTAIR_GITHUB_TOKEN"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given a config file whose MCP server names the variable holding an identity's GitHub token
			path := filepath.Join(t.TempDir(), "config.yaml")
			content := "identities:\n  altair: {token_env: ALTAIR_GITHUB_TOKEN}\nmcp_servers:\n  " + c.server + "\n"
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}

			// When loading it
			_, err := Load(path)

			// Then it fails naming the server, the variable and the identity
			if err == nil || !strings.Contains(err.Error(), "mcp server x") ||
				!strings.Contains(err.Error(), "ALTAIR_GITHUB_TOKEN") || !strings.Contains(err.Error(), "altair") {
				t.Errorf("load error = %v, want one naming mcp server x, ALTAIR_GITHUB_TOKEN and identity altair", err)
			}
		})
	}
}

func TestLoad_KeepsAPasswordInARefusedURLOutOfTheError(t *testing.T) {
	cases := []struct{ name, url, tokenEnv string }{
		{"a scheme that is not http", "htp://u:pw-4f9c2@aws.example.com/mcp", ""},
		{"a token over plain http", "http://u:pw-4f9c2@aws.example.com/mcp", "AWS_TOKEN"},
		{"a password in an https url", "https://u:pw-4f9c2@aws.example.com/mcp", ""},
		{"a url that does not parse", "https://u:pw-4f9c2@aws.example.com:port/mcp", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given a config file whose MCP server has a refused url holding a password
			path := filepath.Join(t.TempDir(), "config.yaml")
			content := "mcp_servers:\n  aws:\n    url: " + c.url + "\n"
			if c.tokenEnv != "" {
				content += "    token_env: " + c.tokenEnv + "\n"
			}
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}

			// When loading it
			_, err := Load(path)

			// Then it fails naming the server, without the password
			if err == nil || !strings.Contains(err.Error(), "mcp server aws") {
				t.Fatalf("load error = %v, want one naming mcp server aws", err)
			}
			if strings.Contains(err.Error(), "pw-4f9c2") {
				t.Errorf("load error = %v, holds the password", err)
			}
		})
	}
}

func TestLoad_AcceptsATokenOverPlainHTTPToALoopbackServer(t *testing.T) {
	cases := []string{"http://127.0.0.1:8931/mcp", "http://localhost:8931/mcp", "http://[::1]:8931/mcp"}
	for _, url := range cases {
		t.Run(url, func(t *testing.T) {
			// Given a config file whose MCP server is reached on this machine over http with a token
			path := filepath.Join(t.TempDir(), "config.yaml")
			content := "mcp_servers:\n  local:\n    url: " + url + "\n    token_env: LOCAL_TOKEN\n"
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}

			// When loading it
			got, err := Load(path)
			// Then it holds the server
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if diff := cmp.Diff(MCPServer{URL: url, TokenEnv: "LOCAL_TOKEN"}, got.MCPServers["local"]); diff != "" {
				t.Errorf("server (-want +got):\n%s", diff)
			}
		})
	}
}

func TestHiddenEnvs_NamesTheIdentitiesTokensAndTheMCPServersAccess(t *testing.T) {
	// Given an identity with a token_env, one with a token_command, a program server with an access variable and a
	// shared variable, and a URL server with a token_env
	c := Config{
		Identities: map[string]Identity{
			"altair": {TokenEnv: "ALTAIR_GITHUB_TOKEN"},
			"vega":   {TokenCommand: []string{"gh", "auth", "token"}},
		},
		MCPServers: map[string]MCPServer{
			"aws":    {Command: []string{"aws-mcp-server"}, Env: []string{"AWS_PROFILE", "HTTPS_PROXY"}},
			"sentry": {URL: "https://mcp.example.com", TokenEnv: "SENTRY_TOKEN"},
		},
	}

	// When asking for the variables kept from the agents
	got := c.HiddenEnvs()

	// Then they are the identity's token_env and the server's access, without the shared variable
	slices.Sort(got)
	if diff := cmp.Diff([]string{"ALTAIR_GITHUB_TOKEN", "AWS_PROFILE", "SENTRY_TOKEN"}, got); diff != "" {
		t.Errorf("HiddenEnvs() mismatch (-want +got):\n%s", diff)
	}
}

// loadConfig writes content as a config file and loads it.
func loadConfig(t *testing.T, content string) (Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

const jiraRepos = "repos:\n  - { path: widgets, github: acme/widgets }\n"

func TestLoad_ReadsTheJiraSiteItsProjectsAndTheTrustedAccounts(t *testing.T) {
	// Given a config whose jira block names a site, project ABC worked on in acme/widgets, and one trusted account
	content := jiraRepos + `jira:
  site: https://acme.atlassian.net/
  projects:
    - { key: ABC, repo: acme/widgets }
  trusted_account_ids: [557058:ann]
`

	// When loading it
	got, err := loadConfig(t, content)
	// Then it holds the site without its slash, the default token_env, the project and the account
	if err != nil {
		t.Fatal(err)
	}
	want := &Jira{
		Site: "https://acme.atlassian.net", TokenEnv: DefaultJiraTokenEnv,
		Projects: []JiraProject{{Key: "ABC", Repo: "acme/widgets"}}, TrustedAccountIDs: []string{"557058:ann"},
	}
	if diff := cmp.Diff(want, got.Jira); diff != "" {
		t.Errorf("jira (-want +got):\n%s", diff)
	}
	if !slices.Contains(got.HiddenEnvs(), DefaultJiraTokenEnv) {
		t.Errorf("HiddenEnvs = %v, want %s among them", got.HiddenEnvs(), DefaultJiraTokenEnv)
	}
}

func TestLoad_ReadsTheStatusAJiraProjectNamesPerStation(t *testing.T) {
	// Given a config whose jira project ABC names a status for build, review and end
	content := jiraRepos + `jira:
  site: https://acme.atlassian.net
  projects:
    - key: ABC
      repo: acme/widgets
      statuses: { build: In Progress, review: In Review, end: Ready for QA }
`

	// When loading it
	got, err := loadConfig(t, content)
	// Then the project holds those statuses by station
	if err != nil {
		t.Fatal(err)
	}
	want := []JiraProject{{Key: "ABC", Repo: "acme/widgets", Statuses: map[string]string{
		"build": "In Progress", "review": "In Review", "end": "Ready for QA",
	}}}
	if diff := cmp.Diff(want, got.Jira.Projects); diff != "" {
		t.Errorf("projects (-want +got):\n%s", diff)
	}
}

func TestLoad_ReadsTheSubTaskStatusesAJiraProjectNames(t *testing.T) {
	// Given a config whose jira project ABC names Done for merged parts and Won't Do for skipped ones
	content := jiraRepos + `jira:
  site: https://acme.atlassian.net
  projects:
    - key: ABC
      repo: acme/widgets
      subtask_statuses: { done: Done, dropped: "Won't Do" }
`

	// When loading it
	got, err := loadConfig(t, content)
	// Then the project holds those sub-task statuses
	if err != nil {
		t.Fatal(err)
	}
	want := []JiraProject{{Key: "ABC", Repo: "acme/widgets", SubtaskStatuses: SubtaskStatuses{
		Done: "Done", Dropped: "Won't Do",
	}}}
	if diff := cmp.Diff(want, got.Jira.Projects); diff != "" {
		t.Errorf("projects (-want +got):\n%s", diff)
	}
}

func TestLoad_ReadsNoJiraWithoutTheBlock(t *testing.T) {
	// Given a config without a jira block
	content := jiraRepos

	// When loading it
	got, err := loadConfig(t, content)
	// Then it holds no Jira
	if err != nil {
		t.Fatal(err)
	}
	if got.Jira != nil {
		t.Errorf("Jira = %+v, want nil", got.Jira)
	}
}

func TestLoad_RefusesAWrongJiraBlockNamingWhatIsWrong(t *testing.T) {
	const site = "jira:\n  site: https://acme.atlassian.net\n"
	const project = "  projects: [{ key: ABC, repo: acme/widgets }]\n"
	for _, tc := range []struct{ name, content, want string }{
		{"no site", "jira:\n" + project, "site"},
		{"a site that is no https address", "jira:\n  site: ftp://acme\n" + project, "https"},
		{"no project", site, "project"},
		{"projects that are no list", site + "  projects: ABC\n", "projects"},
		{"a project key that is no Jira key", site + "  projects: [{ key: abc, repo: acme/widgets }]\n", "abc"},
		{"a project listed twice", site + "  projects: [{ key: ABC, repo: acme/widgets }, { key: ABC, " +
			"repo: acme/widgets }]\n", "twice"},
		{"a repo repos does not list", site + "  projects: [{ key: ABC, repo: acme/gadgets }]\n", "acme/gadgets"},
		{"trusted accounts that are no list", site + project + "  trusted_account_ids: ann\n", "trusted_account_ids"},
		{"the GitHub token's token_env", site + "  token_env: GITHUB_TOKEN\n" + project, "GITHUB_TOKEN"},
		{"the token_env gh reads", site + "  token_env: GH_TOKEN\n" + project, "GH_TOKEN"},
		{
			"an identity's token_env", site + "  token_env: ALTAIR_TOKEN\n" + project +
				"identities:\n  altair: { token_env: ALTAIR_TOKEN }\n", "ALTAIR_TOKEN is identity altair's",
		},
		{"a token_env kept for the program", site + "  token_env: SCHEMATICX_JIRA\n" + project, "SCHEMATICX_JIRA"},
		{"an unknown key", site + project + "  trusted_logins: [ann]\n", "trusted_logins"},
		{
			"statuses that are no mapping", site + "  projects: [{ key: ABC, repo: acme/widgets, statuses: [build] }]\n",
			"ABC",
		},
		{
			"an empty status name", site + "  projects: [{ key: ABC, repo: acme/widgets, statuses: { build: '' } }]\n",
			"ABC",
		},
		{
			"a status that is no name", site + "  projects: [{ key: ABC, repo: acme/widgets, statuses: { build: [x] } }]\n",
			"ABC",
		},
		{
			"a sub-task status key other than done or dropped", site + "  projects: [{ key: ABC, repo: acme/widgets, " +
				"subtask_statuses: { closed: Done } }]\n", "closed",
		},
		{
			"an empty sub-task status name", site + "  projects: [{ key: ABC, repo: acme/widgets, " +
				"subtask_statuses: { done: '' } }]\n", "ABC",
		},
		{
			"sub-task statuses that are no mapping", site + "  projects: [{ key: ABC, repo: acme/widgets, " +
				"subtask_statuses: Done }]\n", "ABC",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a config with tc.name
			content := jiraRepos + tc.content

			// When loading it
			_, err := loadConfig(t, content)

			// Then it is refused naming what is wrong
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Load = %v, want an error naming %q", err, tc.want)
			}
		})
	}
}

func TestLoad_ReadsBackAJiraBlockWriteWrote(t *testing.T) {
	// Given a config with a jira block written to a file
	path := filepath.Join(t.TempDir(), "config.yaml")
	want, err := loadConfig(t, jiraRepos+"jira:\n  site: https://acme.atlassian.net\n  projects: [{ key: ABC, repo: "+
		"acme/widgets }]\n  trusted_account_ids: [ann]\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(path, want); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)
	// Then it holds the same jira block
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want.Jira, got.Jira); diff != "" {
		t.Errorf("jira (-want +got):\n%s", diff)
	}
}

func TestLoad_RefusesAnMCPServerNamingTheJiraAccess(t *testing.T) {
	// Given a config whose jira block reads its access from ACME_JIRA, which an MCP server sends as its token
	content := jiraRepos + `jira:
  site: https://acme.atlassian.net
  token_env: ACME_JIRA
  projects:
    - { key: ABC, repo: acme/widgets }
mcp_servers:
  docs:
    url: https://mcp.example.com
    token_env: ACME_JIRA
`

	// When loading it
	_, err := loadConfig(t, content)

	// Then it is refused, naming the server and the variable
	if err == nil || !strings.Contains(err.Error(), "docs names ACME_JIRA") {
		t.Errorf("err = %v, want a refusal naming docs and ACME_JIRA", err)
	}
}
