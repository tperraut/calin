# Redesign, validated on 2026-12-04

This folder is the source of truth for the look and the behaviour of the Calin web app.
The owner validated it as two interactive prototypes.

| File | What it is |
|---|---|
| `Main.dc.html` | Desktop prototype, 1440 × 900. Template markup plus a small class with sample data and state. |
| `Phone.dc.html` | Phone prototype, 390 × 844. |
| `shots/` | Reference renders of the main states. |

Canvas: https://claude.ai/artifact/11pk8diVz3UmE4jzLyE6wg (private).

## How to read a prototype

- The markup between `<x-dc>` and `</x-dc>` is the screen. `{{ a.b }}` reads a value returned by
  `renderVals()` at the end of the file. `<sc-if>` shows its content when its value is true.
  `<sc-for>` repeats its content for each item of a list.
- The class at the end holds the sample data and one state object. Each view of the app is a
  value of that state.
- To see a state as an image:
  `dc-render Main.dc.html --state '{"view":"github","gh":"pulls"}' --png out.png`
  (`dc-render` is in the home repo, `tools/bin/dc-render`).

## Decisions that the prototypes carry

- **Layout, desktop**: top bar (name, version, new task, open tasks, search), left panel, centre,
  right panel, status bar. On a phone the same content is one column with a bottom bar.
- **Left panel**: GitHub (my issues, pull requests, deployments), then Current tasks with the
  sub-sections pinned, needs you, in progress, done, archived. A task row has two lines: state
  icon and full title, then repo count, pull request count, pin, archive.
- **A task is a team of agents.** The Flow view is a graph: the planner in the centre, the other
  agents around it, links of three kinds (prompt, report, question) with counts. The user opens an
  agent from the graph or from the Agents tab of the right panel. There is no row of agent tabs.
- **An agent's chat** says in one line above the message box, beside the agent's state, what goes on
  in the background: the task's step, who needs the user, how many agents and commands run. It is
  folded by default, unfolds into a list of at most a quarter of the screen, and never covers a
  message.
- **Session tools** are icons with tooltips: Flow, Changes, Terminal, Editor, Artifacts.
- **Right panel**: Info (steps, to-dos, pull requests, issue, artifacts), Changes, Files, Agents.
- **Every section folds** and has an outline. Sub-sections have a line under their title.
- **New task**: free text. An issue is linked only when its link is in the text; starting from an
  issue fills the text with that link. The planner is chosen as tool, then model, then effort.
  The planner chooses the repos.
- **Icons**: Material Symbols for the app. Zed and VS Code keep their own marks. Every icon button
  has a tooltip; on a phone the tooltip shows on a long press.
- **Sizing**: a box wraps its content with a fixed padding. Paddings and margins are multiples of
  4 px. A phone page never scrolls sideways.
- **An address for every view**: view, task, tool, agent, right-panel tab and preview are in the
  URL, so back and forward return exactly where the user was.

## Colours

| Use | Colour |
|---|---|
| Window | `#161b22` |
| Panels, bars, code background | `#0d1117` |
| Cards | `#1c2128` |
| Selected row | `#2a313c` |
| Border | `#3d444d` |
| Text | `#f0f6fc` |
| Muted text | `#9198a1` |
| Accent (selection, links, primary button) | `#4493f8` |

| State | Icon | Colour |
|---|---|---|
| Needs you, question, warning | question mark | `#fd971f` |
| Permission | padlock | `#e6db74` |
| Error | crossed circle | `#f85149` |
| To review | eye | `#ae81ff` |
| Silent (runs, and says nothing) | crossed speaker | `#fd971f` |
| Working | play | `#66d9ef` |
| Done | tick | `#56d364` |

Pull request and issue states keep GitHub's colours: open `#56d364`, draft `#9198a1`,
merged `#ab7df8`, closed `#f85149`. CI tags are short: `✅ CI`, `❌ CI`, `⏳ CI`.

Code uses the GapStyle palette: keyword `#f92672` bold, string `#e6db74`, number `#ae81ff`,
type `#66d9ef`, function `#a6e22e`, parameter `#fd971f`, local `#cbad96`, comment `#808080`,
default `#a9b7c6`.

## Not designed yet

Deployments (how one starts and how Calin knows it is live) and connectors. How an artifact is made
is decided: workspace spec, section 7. The prototypes show the rest with sample data only.
