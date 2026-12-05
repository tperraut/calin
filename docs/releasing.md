# Releasing Calin

A release is cut by hand from GitHub: **Actions → release → Run workflow** on `main`, or
`gh workflow run release.yml --ref main`. Tick **Dry run** to see what would be released without
publishing anything. Nothing else creates a release, and no release happens on a plain push.

## What a run does

1. **Next version.** [git-cliff](https://git-cliff.org) reads the commits since the last `v*` tag
   (configuration: [`cliff.toml`](../cliff.toml)). When nothing releasable has landed, the run
   stops there and says so.
2. **Bump commit.** It sets `version` in `[workspace.package]` of the root `Cargo.toml` (every
   crate inherits it, so `calin --version`, `/api/v1/health` and the web app's top bar follow),
   refreshes `Cargo.lock`, writes `CHANGELOG.md`, and commits `chore(release): vX.Y.Z` on the
   runner. Nothing is pushed yet.
3. **Gate.** `make check` on that commit.
4. **Build.** On that same commit: Linux x86-64 on `ubuntu-22.04` and macOS arm64 on `macos-15`,
   each with `make build` (web app, then the binary that embeds it). Each build checks that the
   binary reports the new version.
5. **Publish.** Only when steps 3 and 4 all passed, and not in a dry run: one atomic push of the
   bump commit to `main` and the tag `vX.Y.Z`, then a GitHub release with the changelog of this
   version as its notes and these assets:

   | Asset | Contents |
   | --- | --- |
   | `calin-vX.Y.Z-linux-x86_64.tar.gz` | `calin`, `LICENSE`, `README.md`, `CHANGELOG.md` |
   | `calin-vX.Y.Z-macos-arm64.tar.gz` | the same, for Apple silicon |
   | `….tar.gz.sha256` | the SHA-256 of each archive; check it with `sha256sum -c` or `shasum -a 256 -c` |

   A dry run stops before this step; its archives can be downloaded from the run's page.

## How the version moves

Commits follow `type(scope): summary`. Older commits that do not are left out.

| Since the last tag | While 0.x | From 1.0 |
| --- | --- | --- |
| A breaking change (`type!:` or a `BREAKING CHANGE:` footer) | minor | major |
| `feat` | minor | minor |
| `fix`, `perf`, `revert` | patch | patch |
| Only `docs`, `refactor`, `test`, `style`, `chore`, `ci`, `build` | no release | no release |

The first release, with no tag yet, is `v0.1.0`. Leaving 0.x is a decision, not a commit type:
it needs a change to the workflow (for example an input that passes `--bump major` to git-cliff).

The changelog lists features, bug fixes, performance, reverts and documentation. Never edit the
version or `CHANGELOG.md` by hand: the next run rewrites both from the commits.

## When a run fails

- **Before the publish job:** nothing left the runner. Fix the cause on `main` and run again.
- **The push is refused** because `main` moved during the run: nothing was published. Run again;
  the new run starts from the new `main`.
- **The publish job failed after the push:** use **Re-run failed jobs** on the same run. It sees
  the tag in place, skips the push, and creates the release or replaces its assets. A new run
  would find nothing to release.

## Good to know

- The bump commit is pushed with the workflow's own token, so it does not start other workflows
  (GitHub's rule for `GITHUB_TOKEN`). It was tested by the gate in step 3.
- If `main` is ever protected (required pull requests or checks), the push in step 5 is refused
  unless the GitHub Actions app may bypass the rule.
- The Linux binary is built against glibc 2.35 (Ubuntu 22.04), so it needs that version or newer.
- The macOS binary is not signed. If macOS refuses to open it, run
  `xattr -d com.apple.quarantine calin` once.
