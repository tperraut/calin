package git

import (
	"testing"

	"calin/internal/proto"
)

// aPatch has the shape `gh pr diff` printed for a real pull request on 2026-12-11.
const aPatch = `diff --git a/src/a.rs b/src/a.rs
index cbdf07e2..3116254b 100644
--- a/src/a.rs
+++ b/src/a.rs
@@ -1,3 +1,3 @@
 keep
-old
+new
 end
diff --git a/src/new.rs b/src/new.rs
new file mode 100644
index 00000000..acd19bcc
--- /dev/null
+++ b/src/new.rs
@@ -0,0 +1,2 @@
+one
+two
\ No newline at end of file
diff --git a/gone.txt b/gone.txt
deleted file mode 100644
index acd19bcc..00000000
--- a/gone.txt
+++ /dev/null
@@ -1 +0,0 @@
-bye
diff --git a/before.rs b/after.rs
similarity index 80%
rename from before.rs
rename to after.rs
index 1111111..2222222 100644
--- a/before.rs
+++ b/after.rs
@@ -1,2 +1,2 @@
-- a removed line that looks like a header
+kept
 same
diff --git a/logo.png b/logo.png
index 1111111..2222222 100644
Binary files a/logo.png and b/logo.png differ
`

func patchPaths(diff proto.PullRequestDiff) []string {
	return mapped(diff.Files, func(file proto.PullRequestFileDiff) string { return file.Path })
}

func TestEachFileHasItsPathStatusCountsAndPatch(t *testing.T) {
	equal(t, ParsePullRequestDiff(aPatch), proto.PullRequestDiff{Files: []proto.PullRequestFileDiff{
		{Path: "src/a.rs", Status: modified, Added: 1, Removed: 1, Patch: "@@ -1,3 +1,3 @@\n keep\n-old\n+new\n end\n"},
		// The marker after the last line is part of the file's patch.
		{Path: "src/new.rs", Status: added, Added: 2, Patch: "@@ -0,0 +1,2 @@\n+one\n+two\n\\ No newline at end of file\n"},
		{Path: "gone.txt", Status: deleted, Removed: 1, Patch: "@@ -1 +0,0 @@\n-bye\n"},
		{Path: "after.rs", OldPath: new("before.rs"), Status: proto.ChangeStatusRenamed, Added: 1, Removed: 1,
			Patch: "@@ -1,2 +1,2 @@\n-- a removed line that looks like a header\n+kept\n same\n"},
		// Binary files list without content.
		{Path: "logo.png", Status: modified, Binary: true},
	}})
}

func TestLineInsideAHunkIsContentWhateverItStartsWith(t *testing.T) {
	diff := ParsePullRequestDiff(`diff --git a/x b/x
--- a/x
+++ b/x
@@ -1 +1,2 @@
 diff --git a/evil b/evil
+more
`)
	equal(t, patchPaths(diff), []string{"x"})
	equal(t, [2]uint32{diff.Files[0].Added, diff.Files[0].Removed}, [2]uint32{1, 0})
}

func TestPathsWithSpacesQuotesAndNonASCIILettersReadBack(t *testing.T) {
	equal(t, patchPaths(ParsePullRequestDiff(`diff --git a/my file.txt b/my file.txt
index 1..2 100644
Binary files a/my file.txt and b/my file.txt differ
diff --git "a/caf\303\251.txt" "b/caf\303\251.txt"
index 1..2 100644
Binary files "a/caf\303\251.txt" and "b/caf\303\251.txt" differ
diff --git a/sp ace.txt b/sp ace.txt
index 1..2 100644
--- a/sp ace.txt`+"\t"+`
+++ b/sp ace.txt`+"\t"+`
@@ -1 +1 @@
-a
+b
`)), []string{"my file.txt", "café.txt", "sp ace.txt"})
	for quoted, path := range map[string]string{
		`"a\tb\nc\\\"d"`: "a\tb\nc\\\"d",
		`"\1\12\1234"`:   "\x01\nS4",
		`"open`:          `"open`,
		`"end\"`:         "end",
		`"`:              `"`,
	} {
		equal(t, unquote(quoted), path, quoted)
	}
}

func TestHunkThatPromisesMoreLinesThanItHasDoesNotSwallowTheNextFile(t *testing.T) {
	diff := ParsePullRequestDiff(`diff --git a/x b/x
--- a/x
+++ b/x
@@ -1,9 +1,9 @@
-a
+b
diff --git a/y b/y
--- a/y
+++ b/y
@@ -1 +1 @@
-c
+d
`)
	equal(t, patchPaths(diff), []string{"x", "y"})
	equal(t, [2]uint32{diff.Files[1].Added, diff.Files[1].Removed}, [2]uint32{1, 1})
}

func TestChangeOfModeAloneIsAModifiedFileWithoutLines(t *testing.T) {
	equal(t, ParsePullRequestDiff("diff --git a/run.sh b/run.sh\nold mode 100644\nnew mode 100755\n").Files,
		[]proto.PullRequestFileDiff{{Path: "run.sh", Status: modified}})
}

func TestMoreFilesThanTheCapAreLeftOutAndTheDiffSaysSo(t *testing.T) {
	diff := parsePatch(aPatch, 2, maxPatchBytes)
	equal(t, patchPaths(diff), []string{"src/a.rs", "src/new.rs"})
	isTrue(t, diff.Truncated)
	// Exactly as many as the cap is not a cut.
	isTrue(t, !parsePatch(aPatch, 5, maxPatchBytes).Truncated)
}

func TestMorePatchTextThanTheCapIsLeftOutFromTheFirstFileThatDoesNotFit(t *testing.T) {
	total := 0
	for _, file := range ParsePullRequestDiff(aPatch).Files {
		total += len(file.Patch)
	}
	first := len(ParsePullRequestDiff(aPatch).Files[0].Patch)
	for _, c := range []struct{ maxBytes, files int }{
		{first + 10, 1},
		// A first file that is over the cap alone leaves nothing, and says so.
		{first - 1, 0},
	} {
		diff := parsePatch(aPatch, maxPatchFiles, c.maxBytes)
		isTrue(t, len(diff.Files) == c.files && diff.Truncated, c, diff)
	}
	// At the cap exactly is no cut.
	isTrue(t, !parsePatch(aPatch, maxPatchFiles, total).Truncated)
}

func TestEmptyDiffHasNoFiles(t *testing.T) {
	equal(t, ParsePullRequestDiff(""), proto.PullRequestDiff{Files: []proto.PullRequestFileDiff{}})
}
