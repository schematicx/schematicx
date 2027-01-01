package engine_test

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// subissueFlowClaude is the fake claude of the whole flow. Plan files three sub-issues, the third blocked by the first,
// and finishes. Build, started fresh, lists the sub-issues, tries to finish, then starts each free todo one, spawns
// implement for it and waits; resumed, it merges each spawn's branch its results name, lists again and starts a round of
// the todo ones now free, or finishes when none is left. Implement writes a file named after its sub-issue and finishes
// without committing. Tool answers land in DIR.
const subissueFlowClaude = `start_round() {
for n in $(grep -o '#[0-9]* \[todo\]' "$1" | sed 's/#\([0-9]*\).*/\1/'); do
tool start_subissue '{"number":'"$n"'}' "DIR/start-$n"
tool spawn '{"station":"implement","title":"Implement #'"$n"'","message":"Build sub-issue #'"$n"'."}'
done
tool wait '{}'
}
case "$prompt" in
*'<spawn_message>'*)
n=$(printf '%s\n' "$prompt" | sed -n 's/.*Build sub-issue #\([0-9][0-9]*\)\..*/\1/p' | head -n 1)
echo "work for #$n" > "sub-$n.txt"
finish_ok
;;
*'At station plan.'*)
tool create_subissue 'CREATE_LABEL' 'DIR/create-1'
first=$(grep -o 'sub-issue #[0-9]*' 'DIR/create-1' | grep -o '[0-9]*$')
tool create_subissue 'CREATE_STYLE'
tool create_subissue '{"title":"Test the button","why":"The plan needs it.","do":["Test it"],"done_when":["It passes"],` +
	`"blocked_by":['"$first"']}' 'DIR/create-3'
finish '{"summary":"Planned.","short":"planned"}'
;;
*)
if [ -z "$resume" ]; then
tool list_subissues '{}' 'DIR/list'
finish '{"summary":"Built.","short":"built"}' 'DIR/early-finish'
start_round 'DIR/list'
else
printf '%s\n' "$prompt" | awk '/^Title: Implement #/ { n = substr($3, 2) } /^Branch: / { print n, $2 }' > 'DIR/merges'
while read -r n b <&3; do
tool merge_subissue '{"number":'"$n"',"branch":"'"$b"'"}' "DIR/merge-$n"
done 3< 'DIR/merges'
tool list_subissues '{}' 'DIR/relist'
if grep -q '\[todo\]' 'DIR/relist'; then
start_round 'DIR/relist'
else
finish '{"summary":"Built.","short":"built"}' 'DIR/finish'
fi
fi
;;
esac`

// subissueFlowFixture is a fixture whose factory plans (create_subissue, then build), builds over sub-issues (spawning
// implement) and implements, with G-1 at plan, reading gh for sub-issues and labels. The clone's git config names an
// author.
func subissueFlowFixture(t *testing.T, gh *subIssuesGitHub) fixture {
	t.Helper()
	f := newFixture(t, "")
	withStations(t, f,
		factory.Station{Name: "plan", Next: to("build"), Tools: []factory.Tool{{Name: "create_subissue"}}},
		factory.Station{
			Name: "build", Next: to(factory.End), Spawns: []string{"implement"},
			Tools: append(slices.Clone(writingTools), factory.Tool{Name: "list_subissues"},
				factory.Tool{Name: "start_subissue"}, factory.Tool{Name: "merge_subissue"},
				factory.Tool{Name: "skip_subissue"}),
		},
		factory.Station{Name: "implement", Next: to(factory.End), Tools: writingTools},
	)
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	f.engine.Labels, f.engine.Tickets = github.IssueTracker{Client: client}, github.IssueTracker{Client: client}
	gitIn(t, f.personClone, "config", "user.name", "test")
	gitIn(t, f.personClone, "config", "user.email", "test@example.com")
	return f
}

func TestSubissueFlow_PlanFilesSubIssuesAndBuildMergesEachThroughASpawnedImplement(t *testing.T) {
	t.Parallel()

	// Given G-1 at plan on issue #7, which has no sub-issue, a plan agent that files three sub-issues, the third blocked
	// by the first, a build agent that spawns implement for each free todo sub-issue in rounds and merges the branches,
	// and implement agents that each leave one file uncommitted
	gh := newSubIssuesGitHub()
	f := subissueFlowFixture(t, gh)
	dir := t.TempDir()
	script := strings.NewReplacer(
		"CREATE_LABEL", subissueArgs("Add the label"),
		"CREATE_STYLE", subissueArgs("Style the button"),
		"DIR", dir,
	).Replace(subissueFlowClaude)
	fakeClaudeStream(t, f.engine, "success.jsonl", script)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then Build's first finish was refused naming a todo sub-issue and its last accepted, #22 was listed as blocked by
	// #20 and started once #20 was merged, G-1's branch holds a merge
	// for each sub-issue with its own Subtask trailer and file, each sub-issue carries the done label, and one
	// blocked_by dependency, #22 on #20, was posted
	early := readToolAnswer(t, filepath.Join(dir, "early-finish"))
	if !early.IsError || !strings.Contains(early.Content[0].Text, "Sub-issues still to build: #20") {
		t.Errorf("first finish = %+v, want it refused naming #20", early)
	}
	if list := readToolAnswer(t, filepath.Join(dir, "list")); !strings.Contains(list.Content[0].Text,
		"#22 [todo, blocked by #20]") {
		t.Errorf("first list = %+v, want #22 blocked by #20", list)
	}
	if start := readToolAnswer(t, filepath.Join(dir, "start-22")); start.IsError {
		t.Errorf("start of #22 = %+v, want it started", start)
	}
	if last := readToolAnswer(t, filepath.Join(dir, "finish")); last.IsError {
		t.Errorf("last finish = %+v, want it accepted", last)
	}
	trailers := strings.Fields(gitIn(t, f.clone, "log", "--merges", "--format=%(trailers:key=Subtask,valueonly)",
		"refs/heads/"+branch))
	slices.Sort(trailers)
	if diff := cmp.Diff([]string{"#20", "#21", "#22"}, trailers); diff != "" {
		t.Errorf("Subtask trailers of the merges on %s (-want +got):\n%s", branch, diff)
	}
	for _, n := range []string{"20", "21", "22"} {
		if content := gitIn(t, f.clone, "show", "refs/heads/"+branch+":sub-"+n+".txt"); content != "work for #"+n+"\n" {
			t.Errorf("sub-%s.txt on %s = %q, want the work for #%s", n, branch, content, n)
		}
	}
	for _, n := range []int{20, 21, 22} {
		if labels := gh.labelsOf(n); !slices.Contains(labels, "factory:subissue-done") {
			t.Errorf("labels of #%d = %v, want factory:subissue-done", n, labels)
		}
	}
	var blockers []prRequest
	for _, p := range gh.posts() {
		if strings.HasSuffix(p.Path, "/dependencies/blocked_by") {
			blockers = append(blockers, p)
		}
	}
	want := []prRequest{{
		Method: "POST", Path: "/repos/acme/widgets/issues/22/dependencies/blocked_by", Body: `{"issue_id":1020}`,
	}}
	if diff := cmp.Diff(want, blockers); diff != "" {
		t.Errorf("blocked_by posts (-want +got):\n%s", diff)
	}
}

func TestSubissueFlow_MergesEachSubIssueAsSchematicxWhenGitNamesNobody(t *testing.T) {
	// Given no global or system git settings, an old clone that names nobody to commit as, G-1 at plan on issue #7, a
	// plan agent that files sub-issues, a build agent that spawns implement for each and merges their branches with
	// merge_subissue, and implement agents that each leave one file uncommitted
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	gh := newSubIssuesGitHub()
	f := subissueFlowFixture(t, gh)
	gitIn(t, f.personClone, "config", "--unset", "user.name")
	gitIn(t, f.personClone, "config", "--unset", "user.email")
	dir := t.TempDir()
	script := strings.NewReplacer(
		"CREATE_LABEL", subissueArgs("Add the label"),
		"CREATE_STYLE", subissueArgs("Style the button"),
		"DIR", dir,
	).Replace(subissueFlowClaude)
	fakeClaudeStream(t, f.engine, "success.jsonl", script)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then every merge succeeded, Build's last finish was accepted and G-1 reached the end, with each sub-issue's
	// commit and merge by Schematicx
	for _, n := range []string{"20", "21", "22"} {
		if merge := readToolAnswer(t, filepath.Join(dir, "merge-"+n)); merge.IsError {
			t.Errorf("merge of #%s = %+v, want it merged", n, merge)
		}
	}
	if last := readToolAnswer(t, filepath.Join(dir, "finish")); last.IsError {
		t.Errorf("last finish = %+v, want it accepted", last)
	}
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone || d.Run.Finish.Next != factory.End {
		t.Errorf("G-1's latest run = %+v, want Build's done and going to the end", d.Run)
	}
	identities := strings.Fields(gitIn(t, f.clone, "log", "--format=%an|%ae|%cn|%ce", "main..refs/heads/"+branch))
	if len(identities) != 6 {
		t.Errorf("commits on %s = %v, want a commit and a merge for each of three sub-issues", branch, identities)
	}
	for _, id := range identities {
		if id != "Schematicx|schematicx@example.com|Schematicx|schematicx@example.com" {
			t.Errorf("commit on %s by %q, want Schematicx as author and committer", branch, id)
		}
	}
}
