package git

import (
	"fmt"
	"os"
	"testing"
	"time"

	"calin/internal/proto"
)

func find(t *testing.T, dir string, userFolder *string) []FoundArtifact {
	t.Helper()
	return must(FindArtifacts(t.Context(), dir, userFolder, 0))(t)
}

func findWithin(t *testing.T, dir string, userFolder *string, visits int) []FoundArtifact {
	t.Helper()
	return must(findArtifacts(t.Context(), dir, userFolder, 0, visits))(t)
}

func artifactPaths(found []FoundArtifact) []string {
	paths := []string{}
	for _, one := range found {
		paths = append(paths, one.Path)
	}
	return sorted(paths)
}

func pathsForUser(found []FoundArtifact) []string {
	paths := []string{}
	for _, one := range found {
		if one.ForUser {
			paths = append(paths, one.Path)
		}
	}
	return sorted(paths)
}

func writeAll(t *testing.T, dir string, paths ...string) {
	t.Helper()
	for _, path := range paths {
		write(t, dir, path, "x")
	}
}

func setModified(t *testing.T, path string, seconds int64) {
	t.Helper()
	check(t, os.Chtimes(path, time.Unix(seconds, 0), time.Unix(seconds, 0)))
}

func TestFileInAnIgnoredFolderIsFoundThoughChangesDoesNotListIt(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	write(t, repo, ".gitignore", ".archify/\n")
	write(t, repo, ".archify/arch-x-1/x.html", "<html/>")
	equal(t, changedNames(t, repo, "HEAD"), []string{".gitignore"})
	found := find(t, repo, nil)
	equal(t, artifactPaths(found), []string{".archify/arch-x-1/x.html"})
	equal(t, found[0].Kind, proto.ArtifactKindHtml)
	equal(t, found[0].Size, 7)
}

func TestOnlyUntrackedFilesAreListedEvenAfterStagingAndCommitting(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	write(t, repo, "AGENTS.md", "v1\n")
	write(t, repo, "docs/diagram.svg", "v1\n")
	commitAll(t, repo, "docs")
	writeAll(t, repo, "README.md", "AGENTS.md", "docs/diagram.svg", "docs/README.md", "docs/shot.png",
		"docs/notes.txt", "node_modules/p/README.md", "target/doc/index.html")

	equal(t, artifactPaths(find(t, repo, nil)), []string{"docs/README.md", "docs/shot.png"})
	git(t, repo, "add", "docs/shot.png")
	equal(t, artifactPaths(find(t, repo, nil)), []string{"docs/README.md"})
	commitAll(t, repo, "work")
	equal(t, artifactPaths(find(t, repo, nil)), []string{})
}

func TestTestOutputIsSkippedWithoutHidingOrdinaryReportsOrScreenshots(t *testing.T) {
	t.Parallel()
	work := newSandbox(t).dir("work")
	writeAll(t, work, "app/coverage/index.html", "app/htmlcov/index.html", "app/test-results/run/failure.png",
		"playwright-report/index.html", "tests/__snapshots__/example.md",
		"app/login.spec.ts-snapshots/desktop.png", "app/cypress/screenshots/login.png", "e2e/shots/desktop.png",
		"app/e2e/screenshots/phone.png", "docs/screenshots/manual.png", "tests/notes.md")
	equal(t, artifactPaths(find(t, work, nil)), []string{"docs/screenshots/manual.png", "tests/notes.md"})
}

func TestFileCountsFromTheExactMillisecondTheSessionStarts(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	writeAll(t, repo, "left-over.html")
	at := find(t, repo, nil)[0].Modified
	equal(t, len(must(FindArtifacts(t.Context(), repo, nil, at))(t)), 1)
	equal(t, len(must(FindArtifacts(t.Context(), repo, nil, at+1))(t)), 0)
}

func TestFolderThatIsNoRepositoryListsEveryFileOfAKind(t *testing.T) {
	t.Parallel()
	work := newSandbox(t).dir("work")
	writeAll(t, work, ".archify/a/a.html", "report.md")
	equal(t, artifactPaths(find(t, work, nil)), []string{".archify/a/a.html", "report.md"})
}

func TestLinkIsNeverFollowedOrListed(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	work, outside := s.dir("work"), s.dir("outside")
	writeAll(t, outside, "secret.html")
	symlink(t, outside+"/secret.html", work, "l.html")
	symlink(t, outside, work, "folder")
	equal(t, artifactPaths(find(t, work, nil)), []string{})
}

func TestFilesDirectlyInTheUserFolderAndArchifyPagesAreForTheUser(t *testing.T) {
	t.Parallel()
	work := newSandbox(t).dir("work")
	writeAll(t, work, "artifacts/report.md", "artifacts/shots/login.png", "artifacts/.archify/a/nested.html",
		".archify/a/page.html", ".archify/a/page.visual-check.html", ".archify/a/page.svg", ".archify/a/notes.md",
		".archify/a/deep/page.html", ".archify/index.html", "app/.archify/a/page.html", "app/artifacts/report.md",
		"draft.md")
	found := find(t, work, new("artifacts"))
	equal(t, len(found), 12)
	equal(t, pathsForUser(found), []string{".archify/a/page.html", "artifacts/report.md"})
}

func TestArtifactsFolderInARepoHoldsOtherFiles(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	writeAll(t, repo, "artifacts/report.md", ".archify/a/page.html")
	found := find(t, repo, nil)
	equal(t, artifactPaths(found), []string{".archify/a/page.html", "artifacts/report.md"})
	equal(t, pathsForUser(found), []string{".archify/a/page.html"})
}

func TestEachGroupHasItsOwnLimitAndKeepsItsNewest(t *testing.T) {
	t.Parallel()
	work := newSandbox(t).dir("work")
	writeAll(t, work, "artifacts/old.md", "oldest-other.md")
	setModified(t, work+"/artifacts/old.md", 1)
	setModified(t, work+"/oldest-other.md", 2)
	fill := func(folder string) {
		for n := range maxPerGroup {
			writeAll(t, work, fmt.Sprintf("%s/%d.md", folder, n))
		}
	}
	listed := func(path string) bool {
		for _, one := range find(t, work, new("artifacts")) {
			if one.Path == path {
				return true
			}
		}
		return false
	}
	fill("scratch")
	found := find(t, work, new("artifacts"))
	equal(t, pathsForUser(found), []string{"artifacts/old.md"})
	equal(t, len(found), maxPerGroup+1)
	isTrue(t, !listed("oldest-other.md"))

	fill("artifacts")
	found = find(t, work, new("artifacts"))
	equal(t, len(pathsForUser(found)), maxPerGroup)
	equal(t, len(found), 2*maxPerGroup)
	isTrue(t, !listed("artifacts/old.md"))
}

func TestTheVisitLimitNeverHidesTheFilesForTheUser(t *testing.T) {
	t.Parallel()
	work := newSandbox(t).dir("work")
	for n := range 30 {
		writeAll(t, work, fmt.Sprintf("%d.md", n), fmt.Sprintf("app-%d/x.md", n), fmt.Sprintf("artifacts/shots/%d.png", n))
	}
	writeAll(t, work, "artifacts/report.md", ".archify/a/page.html")
	// artifacts/ holds 2 entries, .archify/ and .archify/a one each.
	equal(t, pathsForUser(findWithin(t, work, new("artifacts"), 2)),
		[]string{".archify/a/page.html", "artifacts/report.md"})
}

func TestFullFolderForTheUserLeavesTheOthersTheirOwnVisits(t *testing.T) {
	t.Parallel()
	for full, kept := range map[string]string{
		"artifacts": ".archify/a/page.html",
		".archify":  "artifacts/report.md",
	} {
		work := newSandbox(t).dir("work")
		for n := range 10 {
			writeAll(t, work, fmt.Sprintf("%s/%d/x.json", full, n))
		}
		writeAll(t, work, kept, "draft.md")
		equal(t, artifactPaths(findWithin(t, work, new("artifacts"), 5)), []string{kept, "draft.md"}, full)
	}
}

func TestLinkOrACheckoutInPlaceOfAFolderForTheUserIsNotEntered(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	work, outside, other := s.dir("work"), s.dir("outside"), s.dir("other")
	writeAll(t, outside, "secret.html", "a/secret.html")
	symlink(t, outside, work, ".archify")
	symlink(t, outside, work, "artifacts")
	equal(t, artifactPaths(find(t, work, new("artifacts"))), []string{})

	writeAll(t, other, "artifacts/.git", "artifacts/theirs.md")
	// Named `.git`, it makes no repository of the folder around it.
	equal(t, artifactPaths(find(t, other, new("artifacts"))), []string{})
}

func TestAnotherSessionsWorktreeUnderALiveCloneIsNotEntered(t *testing.T) {
	t.Parallel()
	clone := newSandbox(t).repo("clone")
	write(t, clone, ".gitignore", ".worktrees/\n")
	writeAll(t, clone, ".worktrees/other-session/page.html", "mine.html")
	equal(t, artifactPaths(find(t, clone, nil)), []string{"mine.html"})
}

func TestNestedCheckoutIsNotEntered(t *testing.T) {
	t.Parallel()
	work := newSandbox(t).dir("work")
	writeAll(t, work, "repo-a/.git", "repo-a/plan.md", "repo-b/.git/HEAD", "repo-b/plan.md", "notes/plan.md")
	equal(t, artifactPaths(find(t, work, nil)), []string{"notes/plan.md"})
}

func TestTheWalkStopsAfterTheEntriesItMayVisit(t *testing.T) {
	t.Parallel()
	work := newSandbox(t).dir("work")
	for n := range 20 {
		writeAll(t, work, fmt.Sprintf("dir/%d.md", n))
	}
	// `dir` itself is the first of the five.
	equal(t, len(findWithin(t, work, nil, 5)), 4)
	equal(t, len(findWithin(t, work, nil, 1000)), 20)
}

func TestArtifactLinkInsideTheDirectoryIsRefusedWhateverItPointsAt(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	writeAll(t, repo, ".env", "a.html")
	symlink(t, ".env", repo, "x.html")
	symlink(t, "a.html", repo, "b.html")
	for _, link := range []string{"x.html", "b.html"} {
		equal(t, fails[*InvalidPathError](t, second(ReadArtifact(repo, link, 100)), link).Reason, "is a symlink")
	}
}

func TestReadingRefusesWhatIsNotAnArtifactOrLeavesTheDirectory(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	repo, outside := s.repo("repo"), s.dir("outside")
	writeAll(t, outside, "secret.html")
	write(t, repo, "a.html", "<html/>")
	write(t, repo, "big.md", "0123456789")
	symlink(t, outside+"/secret.html", repo, "l.html")

	equal(t, string(must(ReadArtifact(repo, "a.html", 100))(t)), "<html/>")
	for _, bad := range []string{"src", "../outside/secret.html", "l.html", ".git/x.html", "a.txt", ""} {
		fails[*InvalidPathError](t, second(ReadArtifact(repo, bad, 100)), bad)
	}
	fails[*InvalidPathError](t, second(ReadArtifact(repo, "big.md", 5)))
	fails[*NotFoundError](t, second(ReadArtifact(repo, "absent.md", 5)))
}
