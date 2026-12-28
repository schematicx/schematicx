package engine

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// recordedDiff is a diff as GitHub's compare renders it: a file edited in two hunks, a new file, a file whose one hunk
// only deletes, a renamed file with an edit, a pure rename and a deleted file.
const recordedDiff = `diff --git a/main.go b/main.go
index 1111111..2222222 100644
--- a/main.go
+++ b/main.go
@@ -1,3 +1,5 @@
 package main

+import "fmt"
+
 func main() {
@@ -10,3 +11,3 @@ func main() {
 	a := 1
-	b := 2
+	b := 3
 	_ = a
diff --git a/new.txt b/new.txt
new file mode 100644
index 0000000..3333333
--- /dev/null
+++ b/new.txt
@@ -0,0 +1,2 @@
+one
+two
diff --git a/trim.txt b/trim.txt
index 4444444..5555555 100644
--- a/trim.txt
+++ b/trim.txt
@@ -3,2 +2,0 @@ keep
-gone
-also gone
diff --git a/old/name.go b/new/name.go
similarity index 90%
rename from old/name.go
rename to new/name.go
index 6666666..7777777 100644
--- a/old/name.go
+++ b/new/name.go
@@ -7 +7 @@ package name
-var x = 1
+var x = 2
diff --git a/moved.txt b/kept.txt
similarity index 100%
rename from moved.txt
rename to kept.txt
diff --git a/dead.txt b/dead.txt
deleted file mode 100644
index 8888888..0000000
--- a/dead.txt
+++ /dev/null
@@ -1 +0,0 @@
-dead
`

func TestNewSideLines_AnswersEachFilesAddedAndContextLines(t *testing.T) {
	t.Parallel()

	// Given a recorded diff with several hunks in one file, a new file, a deletion-only hunk, renames and a deletion
	diff := recordedDiff

	// When its new-side lines are worked out
	got := newSideLines(diff)

	// Then each file has its added and context lines on the new side, the deletion-only and pure-rename files have
	// none, the renamed files are named by their new path, and the deleted file is left out
	want := map[string]map[int]bool{
		"main.go":     {1: true, 2: true, 3: true, 4: true, 5: true, 11: true, 12: true, 13: true},
		"new.txt":     {1: true, 2: true},
		"trim.txt":    {},
		"new/name.go": {7: true},
		"kept.txt":    {},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("new-side lines (-want +got):\n%s", diff)
	}
}

func TestNewSideLines_ReadsAHunkLineThatLooksLikeAFileHeaderAsContent(t *testing.T) {
	t.Parallel()

	// Given a diff whose hunk adds a line starting "++ b/other" and removes one starting "-- a/other"
	diff := "diff --git a/notes.md b/notes.md\n--- a/notes.md\n+++ b/notes.md\n@@ -1,2 +1,2 @@\n" +
		" first\n--- a/other\n+++ b/other\n"

	// When its new-side lines are worked out
	got := newSideLines(diff)

	// Then only notes.md is named, with its context and added line
	want := map[string]map[int]bool{"notes.md": {1: true, 2: true}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("new-side lines (-want +got):\n%s", diff)
	}
}

func TestNewSideLines_DecodesThePathsGitQuotes(t *testing.T) {
	t.Parallel()

	// Given a diff that edits café.txt and renames a file to naïve.md, each path quoted with octal escapes as git does
	diff := `diff --git "a/caf\303\251.txt" "b/caf\303\251.txt"` + "\n" +
		"index 1111111..2222222 100644\n" +
		`--- "a/caf\303\251.txt"` + "\n" +
		`+++ "b/caf\303\251.txt"` + "\n" +
		"@@ -1 +1 @@\n-old\n+new\n" +
		`diff --git a/plain.md "b/na\303\257ve.md"` + "\n" +
		"similarity index 100%\n" +
		"rename from plain.md\n" +
		`rename to "na\303\257ve.md"` + "\n"

	// When its new-side lines are worked out
	got := newSideLines(diff)

	// Then each file is named by its decoded new path
	want := map[string]map[int]bool{"café.txt": {1: true}, "naïve.md": {}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("new-side lines (-want +got):\n%s", diff)
	}
}

func TestNewSideLines_LeavesOutTheTabGitPutsAfterANameWithASpace(t *testing.T) {
	t.Parallel()

	// Given a diff that edits "space name.txt" and "spaced é.md", whose file headers git ends with a TAB
	diff := "diff --git a/space name.txt b/space name.txt\n" +
		"index 1111111..2222222 100644\n" +
		"--- a/space name.txt\t\n" +
		"+++ b/space name.txt\t\n" +
		"@@ -1 +1 @@\n-old\n+new\n" +
		`diff --git "a/spaced \303\251.md" "b/spaced \303\251.md"` + "\n" +
		"index 3333333..4444444 100644\n" +
		`--- "a/spaced \303\251.md"` + "\t\n" +
		`+++ "b/spaced \303\251.md"` + "\t\n" +
		"@@ -1 +1 @@\n-old\n+new\n"

	// When its new-side lines are worked out
	got := newSideLines(diff)

	// Then each file is named by its path without the TAB
	want := map[string]map[int]bool{"space name.txt": {1: true}, "spaced é.md": {1: true}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("new-side lines (-want +got):\n%s", diff)
	}
}
