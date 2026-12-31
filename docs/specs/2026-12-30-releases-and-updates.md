# Releases and updates

A push to `main` with something to release publishes a GitHub release holding two binaries. A
released Calin finds it, shows it, and replaces itself when the user confirms.

## 1. What both sides rely on

- A version is `MAJOR.MINOR.PATCH`; its tag and release title are `vMAJOR.MINOR.PATCH`.
- A release has exactly two assets, each the executable itself: `calin-linux-amd64` and
  `calin-darwin-arm64` (`calin-<GOOS>-<GOARCH>`). GitHub gives each one's SHA-256 as the asset's
  `digest`.
- The release build sets `calin/internal/server.Version` with `-ldflags -X`. Every other build says
  `dev`, and a `dev` build never checks for updates nor offers one.
- The release body is the version's section of `CHANGELOG.md`, without its heading.

## 2. Version and changelog

Read from the commits since the last `v*` tag reachable from `main`, by subject and body:

| Commits hold | Next version |
| --- | --- |
| `type!:` or a `BREAKING CHANGE:` footer | major; minor while the major is 0 |
| `feat` | minor |
| `fix`, `perf` | patch |
| nothing of these | no release |

With no tag yet, the version is 0.1.0 and its notes say "First release." `CHANGELOG.md` has the
newest version first, each with its date and its breaking changes, features, fixes and performance
work, linked to their commits. Going to 1.0 is a person's decision: push the tag by hand.

## 3. The release

One workflow, so the checks and the release share a run. On `main`, runs wait for each other and
are never cancelled: a cancelled publication would stay half done.

1. **Plan**: the next version and its notes. Nothing to release stops here, before any build.
2. **Check and build**, all at once: `make ci`, and each binary on a runner of its own system. Each
   binary is started before it is kept. Nothing outside the run is written.
3. **Publish**, only when all of them passed, and with **Recover** the only job that may write to
   the repository: a draft release with both binaries; then the changelog commit and the tag in one atomic push;
   then the draft is made public.
4. **Recover**, only when Publish failed or was cancelled: undoes what a killed job could not.

Two releases never race. The publish job holds a lock of its own (`concurrency: release`), whatever
starts it, on top of the runs of `main` waiting for each other; and the push is refused when `main`
is not at the commit that was built or when the tag exists.

`main` moved since the run started: publish nothing; the run of the newer push releases both.

Until it is public, the draft's notes start with an HTML comment that names the run and its
changelog commit, and says the release is unfinished. Undoing works from that mark, by release id,
since drafts can share a tag:

- A failure in step 3 undoes what its own run made. Recover, and Publish before it starts, undo
  every marked draft; the lock means that no live run owns one.
- Undone in this order: `main` goes back to before the changelog commit, by a push with a lease on
  that very commit, so that nobody's later work is lost; the tag; the draft. The draft goes last
  because it is what shows that something is left, should the undoing itself be killed.
- `main` and the tag move only when the tag is on the very commit the mark names and no public
  release has that tag. A public release and a draft without the mark are never touched.
- When Recover is lost too, the next Publish undoes the leftover. If that changes the next version,
  it stops, and running the whole workflow again releases.

The Linux binary is static: it runs on any distribution. The Mac binary is not notarized.

## 4. Finding an update

The server reads the latest release from GitHub's public API at start and then every
`update_check_minutes` (Settings; default 15, 0 is never). A change applies at once. Never in dry
run. A failed check is logged, keeps what was known and waits for its next turn. Drafts,
pre-releases, a version that is not newer and a release without this system's binary or its digest
offer nothing.

For tests, `CALIN_UNSAFE_DEV_UPDATE_URL` names a stand-in for GitHub, plain http on loopback only. It
is read in dry run too.

## 5. Applying it

A **confirmed** action (`2026-11-29-github-work.md`, section 7), bound to the version the dialog
named. One at a time.

1. Download the binary next to the running one, over HTTPS, with a size limit; compare its size and
   SHA-256 with the release's; run it with `--version` and compare the answer.
2. Keep the running binary beside it as `<name>.previous`, and rename the new one into place.
3. Stop as on SIGTERM, then `exec` the new binary: same process id, arguments, environment and
   terminal.
4. When the new version ends before it listens, the previous binary is put back and started, and
   the app says so.

The old process tells the next one what happened in an environment variable, which that one removes
at once. A version put back is not on trial, so this never loops. It cannot notice a new version that
hangs, that is killed, or that crashes outside its main goroutine or before `main`.

A failure before step 2 changes nothing and is shown. Running agents stop, and their sessions are
marked failed as in any restart; the dialog says how many tasks that is.

A binary its user cannot replace (a `calin server install` service, a read-only folder) still shows
the update, with the reason and the commands to run instead of the button.

## 6. In the app

An icon always in the status bar, after Google Cloud's. With a green dot while an update is available:
a click opens the update's dialog. Without one, a click looks for an update now, then opens the
dialog, or says that this version is the latest or why the look failed. It is greyed out where Calin
never looks (a `dev` build, a dry run). On a phone, a filled icon in the top bar, only while an update
is available.

The dialog names both versions, draws the notes as the app draws a GitHub description (plain tags
only: no script, no image from elsewhere) and scrolls them alone when they are long, warns about
running tasks and asks to confirm. From then on a full-screen loader takes every click and key,
in every open tab, until the server answers again; then the page reloads. When the update failed
or went back, the page opens again and says why. After 7 minutes (5 for the download, the rest
for the trial and the restart) the loader offers to reload, so that no tab stays locked. A tab
that was away during the update reloads when it finds another version than its own.
