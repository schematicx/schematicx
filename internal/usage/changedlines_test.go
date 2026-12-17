package usage_test

import (
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/usage"
)

// Recreates ChangedLinesTest of the old engine at 723c29a5.

func file(path string, hunks ...string) string {
	return "diff --git a/" + path + " b/" + path + "\nindex 1111111..2222222 100644\n--- a/" + path + "\n+++ b/" +
		path + "\n" + strings.Join(hunks, "")
}

func hunk(lines ...string) string {
	return "@@ -1,1 +1,1 @@\n" + strings.Join(lines, "\n") + "\n"
}

func generatedFiles() string {
	var b strings.Builder
	for _, p := range []string{
		"web/package-lock.json", "yarn.lock", "web/src/__snapshots__/App.test.tsx.snap", "a/b.snap", "design/app.html",
	} {
		b.WriteString(file(p, hunk("+generated "+p)))
	}
	return b.String()
}

func TestChangedLines_CountsOnlyTheLinesAChangeReallyTouched(t *testing.T) {
	tests := []struct {
		name string
		diff string
		want int
	}{
		{
			name: "AHunkThatAddsThreeLinesCountsEach",
			diff: file("src/A.kt", hunk("+val a = 1", "+val b = 2", "+val c = 3")),
			want: 3,
		},
		{
			name: "AModifiedLineCountsOnce",
			diff: file("src/A.kt", hunk("-val a = 1", "-val b = 2", "+val a = 10", "+val b = 20", "+val c = 30")),
			want: 3,
		},
		{
			name: "ABlockMovedBetweenFilesCountsNothing",
			diff: file("src/A.kt", hunk("-fun moved() {", "-    work()", "-}")) +
				file("src/B.kt", hunk("+fun moved() {", "+        work()", "+}", "+val added = 1")),
			want: 1,
		},
		{
			name: "TextAddedTwiceAndDeletedOnceDropsOnePair",
			diff: file("src/A.kt", hunk("-x()")) + file("src/B.kt", hunk("+x()", "+x()")),
			want: 1,
		},
		{
			name: "BlankLinesCountNothing",
			diff: file("src/A.kt", hunk("+", "+   ", "-", "+val a = 1")),
			want: 1,
		},
		{
			name: "LockfilesSnapshotsAndTheDesignCountNothing",
			diff: generatedFiles() + file("web/src/App.tsx", hunk("+real()")),
			want: 1,
		},
		{
			name: "ABinaryFileCountsNothingWhileNewAndDeletedFilesCountTheirLines",
			diff: "diff --git a/img.png b/img.png\nnew file mode 100644\nindex 0000000..1111111\n" +
				"Binary files /dev/null and b/img.png differ\n" +
				"diff --git a/new.kt b/new.kt\nnew file mode 100644\n--- /dev/null\n+++ b/new.kt\n" +
				hunk("+one()", "+two()") +
				"diff --git a/package-lock.json b/package-lock.json\ndeleted file mode 100644\n" +
				"--- a/package-lock.json\n+++ /dev/null\n" + hunk("-lock"),
			want: 2,
		},
		{
			name: "ADeletedFileUnderATopLevelBDirectoryKeepsItsPath",
			diff: "diff --git a/b/design/x.go b/b/design/x.go\ndeleted file mode 100644\n" +
				"--- a/b/design/x.go\n+++ /dev/null\n" + hunk("-gone()"),
			want: 1,
		},
		{
			name: "EachHunkCountsItsOwnLargerSide",
			diff: file("src/A.kt", hunk("-a()", "+b()", "+c()"), hunk("-d()", "-e()", "-f()", "+g()")),
			want: 5,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given the diff of the case

			// When counting its changed lines
			got := usage.ChangedLines(tt.diff)

			// Then the count is the case's
			if got != tt.want {
				t.Errorf("ChangedLines = %d, want %d", got, tt.want)
			}
		})
	}
}
