---
name: Calin
description: A dark, dense workbench for watching and steering coding agents, on a desk or a phone.
colors:
  bg: "#0d0d0d"
  surface: "#171717"
  sunken: "#222222"
  line: "#2a2a2a"
  line-strong: "#666666"
  fg: "#fafafa"
  muted: "#a3a3a3"
  accent: "#8f86e8"
  accent-fill: "#6457e8"
  accent-fg: "#ffffff"
  accent-soft: "#232136"
  tone-attention: "#fbbf24"
  tone-success: "#34d399"
  tone-danger: "#f87171"
  attention-soft: "#292418"
  danger-soft: "#311c1c"
  state-open: "#3fb950"
  state-neutral: "#9198a1"
  state-done: "#ab7df8"
  state-closed: "#f85149"
  bg-light: "#fafafa"
  surface-light: "#ffffff"
  sunken-light: "#f2f2f2"
  line-light: "#e5e5e5"
  line-strong-light: "#8f8f8f"
  fg-light: "#171717"
  muted-light: "#5c5c5c"
  accent-light: "#5b52c7"
  accent-fill-light: "#5b52c7"
  accent-fg-light: "#ffffff"
  accent-soft-light: "#ebeaf8"
  tone-attention-light: "#a34a07"
  tone-success-light: "#047857"
  tone-danger-light: "#b91c1c"
  attention-soft-light: "#fef6e0"
  danger-soft-light: "#fdeeee"
  state-open-light: "#1a7f37"
  state-neutral-light: "#59636e"
  state-done-light: "#8250df"
  state-closed-light: "#d1242f"
typography:
  title:
    fontFamily: "Inter Variable, system-ui, sans-serif"
    fontSize: "1.125rem"
    fontWeight: 600
    lineHeight: 1.4
  body:
    fontFamily: "Inter Variable, system-ui, sans-serif"
    fontSize: "0.875rem"
    fontWeight: 400
    lineHeight: 1.45
  body-small:
    fontFamily: "Inter Variable, system-ui, sans-serif"
    fontSize: "0.8125rem"
    fontWeight: 400
    lineHeight: 1.45
  label:
    fontFamily: "Inter Variable, system-ui, sans-serif"
    fontSize: "0.75rem"
    fontWeight: 500
    lineHeight: 1.4
  code:
    fontFamily: "JetBrains Mono Variable, ui-monospace, monospace"
    fontSize: "0.8125rem"
    fontWeight: 400
    lineHeight: 1.5
rounded:
  chip: "6px"
  control: "8px"
  pill: "9999px"
spacing:
  unit: "3.25px"
  unit-touch: "4px"
  control: "36px"
  touch: "44px"
components:
  button:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.fg}"
    rounded: "{rounded.control}"
    padding: "0 0.75rem"
    height: "36px"
  button-primary:
    backgroundColor: "{colors.accent-fill}"
    textColor: "{colors.accent-fg}"
    rounded: "{rounded.control}"
    padding: "0 0.75rem"
    height: "36px"
  field:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.fg}"
    rounded: "{rounded.control}"
    height: "36px"
  choice-checked:
    backgroundColor: "{colors.accent-soft}"
    textColor: "{colors.fg}"
    rounded: "{rounded.control}"
    height: "36px"
  badge:
    backgroundColor: "{colors.sunken}"
    rounded: "{rounded.pill}"
    padding: "2px 8px"
    typography: "{typography.label}"
---

# Design System: Calin

## Overview

**Creative North Star: "The Bench After Dark"**

Calin is a bench a developer comes back to all day and late into the night: sessions side by side,
a transcript next to its diff, a terminal one tab away. The room is near-black so that the work
is the brightest thing in it. Content (agent text, code, diffs, terminal output, the graph) fills
the space; chrome is hairlines, small labels and one neutral sans. Color is spent on one thing at
a time: what needs the user.

The look follows cezar, the tool Calin is inspired by: dark first, near-black neutrals with no
tint, dense type and controls, Inter and JetBrains Mono, one violet accent. Calin takes the
general visual system only, never cezar's name, logo or brand face.

The same system runs at 360 px and at 1440 px. On a phone one thing is shown at a time, targets
are 44 px and the sessions list is the home screen. From 1024 px with a mouse or a trackpad
(`lg` and a fine pointer) the whole interface tightens by one step: smaller spacing, 36 px
controls, 14 px body. Nothing is decorative: no gradients, no illustrations, no shadows at rest,
no motion without a state change behind it.

Dark is the theme the system is designed in; light is its full equal, not an afterthought. The
reader picks System, Light or Dark in Settings; System, the default, follows the device. The
choice is applied before the first paint.

**Key Characteristics:**

- Pure neutral grays from `#0d0d0d` up, one violet accent, three status tones that always come
  with a word, and GitHub's own colors for the states of pull requests and issues.
- Hairline borders and tonal steps (bg, surface, sunken) instead of shadows.
- Inter for prose and UI, JetBrains Mono for anything the machine wrote; both served by Calin
  itself.
- Dense on a desk (36 px controls, 14 px body, 13 px secondary, 12 px labels), touch-sized on a
  phone (44 px targets, 15 px body, 16 px form text so iOS does not zoom).

## Colors

A neutral ramp with no hue at all, from near-black to off-white, and a single violet. Status tones
are the only other hues; each is lifted in dark and deepened in light until it keeps AA as text.

### Primary

- **Violet** (`accent`): links, the selected tab, the focus ring, checked choices and pressed
  toggles (on `accent-soft`), the user's own messages (on `accent-soft`). In dark it is a pale
  violet (`#8f86e8`, 5.8:1 on Surface); in light a deep one (`#5b52c7`, 6.0:1 on white).
- **Violet fill** (`accent-fill`, with `accent-fg` text): the primary button, one per view. In
  dark it is deeper than the ink (`#6457e8`) so white text keeps 5.2:1 and the fill does not
  outshine every other control; in light fill and ink are one color.

### Neutral

- **Room** (`bg`): the page and the app frame. `#0d0d0d` / `#fafafa`.
- **Surface** (`surface`): cards, inputs, buttons, panels, bars, the editor and terminal.
  `#171717` / `#ffffff`.
- **Fill** (`sunken`): code wells, chips and badges, notice bands, hover fills, disabled fields,
  the graph's repo nodes. In dark it is one step lighter than Surface (`#222222`), as near-black
  interfaces raise what they fill; in light one step darker (`#f2f2f2`).
- **Hairline** (`line`): every border and divider. `#2a2a2a` / `#e5e5e5`.
- **Edge** (`line-strong`): the border of fields and the search box, and scrollbar thumbs; 3:1
  against Surface so a field's boundary can be seen (WCAG 1.4.11). `#666666` / `#8f8f8f`.
- **Ink** (`fg`) and **Pencil** (`muted`): text. Pencil is secondary text and keeps at least
  4.5:1 on every surface it sits on (`#a3a3a3`: 7.1:1 on Surface, 6.2:1 on Fill; `#5c5c5c`:
  6.4:1 on Room, 6.0:1 on Fill).

### Status

- **Attention** (`tone-attention`, on `attention-soft`): waiting for you, review, permission and
  question cards. Only what needs the user: the dry-run banner and neutral notices use Fill.
  Amber `#fbbf24` / `#a34a07`.
- **Success** (`tone-success`): done, passed, added lines. Emerald `#34d399` / `#047857`.
- **Danger** (`tone-danger`, on `danger-soft`): failed, denied, deleted lines, destructive
  actions. Red `#f87171` / `#b91c1c`.
- **Active** is the accent; **Neutral** is Pencil.

### GitHub states

The one exception to a single violet and three tones, decided by the user: the state of a pull
request or an issue reads in GitHub's own colors and icons, so it looks as it does on GitHub. The
values are Primer's (`@primer/primitives` 11.10: `fgColor-open`, `-neutral`, `-done`,
`-closed`), dark / light:

- **Open** (`state-open`): green, `#3fb950` / `#1a7f37`. An open pull request (git-pull-request
  icon) or issue (issue-opened).
- **Neutral** (`state-neutral`): gray, `#9198a1` / `#59636e`. A draft pull request
  (git-pull-request-draft), an issue closed as not planned (skip).
- **Done** (`state-done`): purple, `#ab7df8` / `#8250df`. A merged pull request (git-merge), an
  issue closed as completed (issue-closed), and a closed issue whose reason is not known.
- **Closed** (`state-closed`): red, `#f85149` / `#d1242f`. A pull request closed without a merge
  (git-pull-request-closed).

Each keeps 4.5:1 on Room, Surface and Fill in both themes (the lowest, done on light Fill, is
4.5:1). They color a state's icon and word only, through the one component that says a state
(`apps/web/src/components/WorkState.tsx`): the icon, then the word. They are never a fill, a
border or a button: the done purple is a small icon and label, so it is not taken for the violet
of the primary action, which stays the only violet fill. Checks, review and CI runs stay in the
status tones (failing in Danger, changes requested in Attention, passing and approved in Success).

Panel-scoped tokens extend these: editor and diff colors and the syntax palette
(`apps/web/src/panels/editor/editor.css`), the ANSI palette
(`apps/web/src/panels/terminal/terminal.css`) and the timeline's series colors
(`apps/web/src/panels/graph/graph.css`). Each has a dark and a light value.

### Themes

Every color token is defined twice in the stylesheets: once on `:root` (dark, the designed theme)
and once on `:root[data-theme="light"]`. Nothing else decides the theme:

- `apps/web/public/theme.js`, a blocking classic script in the page head, sets `data-theme` before
  the first paint from the stored choice (`calin.theme.v1` in local storage) or, without one, from
  `prefers-color-scheme`. The CSP allows no inline script, so it is a file.
- `apps/web/src/lib/theme.ts` keeps it current: the choice made in Settings → Theme (System,
  Light, Dark; System is the default) and system changes while the choice is System. It also sets
  the `theme-color` meta tags to `bg`, so the browser's bar matches.
- `color-scheme` follows `data-theme`, so native controls and scrollbars switch too.
- What paints with concrete colors reads the tokens and listens for `data-theme` changes
  (`watchTheme`): the xterm theme and CodeMirror's dark flag. The graph, the timeline, the usage
  chart, diffs and syntax highlighting use the tokens directly.

Light is not an inversion of dark: Room is the lightest-but-one step and Surface is white, Fill
steps down, text is near-black, and each tone is deepened until it keeps 4.5:1 on white.

### Named Rules

**The Two Values Rule.** A color token without a light value is a bug.

**The One Violet Rule.** Violet marks where the user acts; the tones mark status. Nothing is
colored for decoration, and no second accent comes in. GitHub's state colors for pull requests
and issues are the one exception, and only for a state's icon and word (above).

**The Word Beside The Dot Rule.** A status is a dot and a word, never color alone.

## Typography

**Body Font:** Inter (variable, `Inter Variable`), then `system-ui`.
**Mono Font:** JetBrains Mono (variable, `JetBrains Mono Variable`), then `ui-monospace`.

Both come from the `@fontsource-variable/inter` and `@fontsource-variable/jetbrains-mono`
packages (SIL OFL 1.1), are bundled into the app and served from its own origin: the CSP allows no
third-party font. Only the latin and latin-ext subsets ship (189 KB for the four files, which the
service worker pre-caches); other scripts fall back to the system faces. `font-display: swap`.

**Character:** neutral and exact. Inter keeps dense UI text legible at 12–14 px; JetBrains Mono
marks everything that came from a machine (paths, branches, commands, costs, ids) and is the face
of the editor, the diff and the terminal.

### Hierarchy

Desktop values (`lg` and a fine pointer); phone values in brackets.

- **Title** (600, 18 px [20 px]): one per page: Settings, Usage, Automations, an automation, the
  error and not-found screens. A session's title in its header stays at body size (600): the
  header is dense and the transcript is the page.
- **Section** (500–600, 13 px [14 px]): headings inside a page and panel, labels of fields.
- **Body** (400, 14 px [15 px], line height 1.45): transcript prose, list rows.
- **Secondary** (400, 13 px [14 px]): descriptions, table cells, panel text.
- **Label** (500, 12 px): badges, hints, metadata, timestamps.
- **Code** (13 px mono, line height 1.5): editor, diff, terminal (terminal size is its own).
- **Form text**: 14 px on a desk, 16 px on a phone so iOS does not zoom on focus.

### Named Rules

**The Machine Wrote It Rule.** Paths, branch names, commands, ids and amounts are mono; prose is
never mono.

## Layout

- Phone first: one column, 12 px gutters, the sessions list on top of the composer at home, a
  session full screen with its panels as tabs.
- From 1024 px (`lg`): a sidebar on Surface (brand, the primary New session button, the pages
  with their icons, the summary of what needs you, the sessions, a status footer), resizable by its
  edge from 264 to 420 px (288 by default) and foldable to a 56 px rail of icons with its button or
  Ctrl+B (Cmd+B on a Mac; not inside the terminal, whose shell reads Ctrl+B; rebindable in
  Settings → Keyboard); both are kept in this browser. Ctrl+K opens the command palette, a sheet
  over the page with one field and a list. A session shows its transcript and one side panel side by side, the pane resizable.
  Forms and settings sit in a centered column of at most 672 px.
- On a phone the pages are a bar of icons and words at the bottom of every screen but a session's
  (which keeps its bottom for the message box), in a thumb's reach.
- Density is one lever: Tailwind's spacing unit (`--spacing`) is 4 px, and 3.25 px from `lg` with
  a fine pointer. Every padding, gap and `min-h-11` target follows it, so a target is 44 px on a
  phone or a tablet and about 36 px on a desk.
- Every interactive target is at least 44 px on a touch screen (`min-h-11`, `.btn`); with a fine
  pointer the same classes give about 36 px.
- The safe areas of a phone are honored at the frame (`pt-safe`, `pb-safe`, `px-safe`).

## Elevation & Depth

Flat by default. Depth comes from the three tonal steps (bg, surface, sunken) and hairlines.
Shadows appear only on things that float over content: popovers and sheets, the graph's legend and
details sheet, the "jump to latest" button, the connection indicator.

### Named Rules

**The Flat-At-Rest Rule.** Nothing at rest casts a shadow; a shadow means "this floats above".

## Shapes

Rounded controls (8 px) for buttons, fields, cards and choice boxes; 6 px for chips and code
wells; full pills for badges and counts; square edges for panes and the frame. Borders are 1 px
hairlines; a 2 px violet outline with a 2 px offset is the one focus style.

## Components

### Buttons

- **Shape:** 8 px radius, 36 px tall on a desk and 44 × 44 px on a touch screen, 1 px hairline
  border, 500 weight.
- **Default:** Surface background, Ink text. Hover fills it with Fill.
- **Primary:** Violet fill, white text, in both themes. One per view. Hover brightens it a step.
- **Ghost** (`.btn-ghost`): back arrows, close buttons, toolbar actions (Wrap, Find): no box,
  Pencil text until pointed at, then Fill and Ink.
- **Pressed toggle:** `aria-pressed="true"` fills it with `accent-soft` under a Violet border, so
  the state does not rest on hue alone.
- **Disabled:** half opacity, not-allowed cursor. A disabled primary drops its fill: no
  background, hairline border, Pencil text, so it never reads as live.

### Choices

A radio group drawn as a row or stack of boxes (`.choice`): control height, hairline border, 8 px
radius; the checked one gets a Violet border on `accent-soft`. Used for permission modes,
automation triggers and the theme.

### Badges

A pill on Fill with no border: a 6 px dot and a 12 px word in the status tone. Running,
preparing and waiting dots pulse unless reduced motion is asked for.

### Inputs / Fields

Surface background, Edge border (3:1), 8 px radius, control height; Pencil placeholders; disabled
fields sink to Fill. Errors are a sentence in Danger under the field, tied by `aria-describedby`.

### Navigation

The sidebar's pages are rows of an icon and a 13 px word in Pencil, 500 weight, filled with Fill
when pointed at; the page that is open is filled with Fill and reads Ink. Folded to its rail, a
page is its icon alone, named by `aria-label` and a title. The phone's bar has the same pages,
Sessions first, each an icon over an 11 px word; the open one reads Violet. Panel tabs are a row
of text tabs with a 2 px Violet underline on the selected one and a count pill.

### Status footer

The foot of the desk's sidebar, in 12 px Pencil: a dot and a word for the live connection
(Connected, or Reconnecting… pulsing in Attention), "Dry run: agents are simulated" in dry run (the
phone keeps its banner on top instead), the plan's fullest window linking to Usage, the build's
version in mono, and a theme button that steps System, Light, Dark (the same choice as Settings).

### Icons

Calin's own, hand-drawn in `apps/web/src/components/Icon.tsx`: a 24-unit grid, one 1.5 px stroke
on screen at every size (`vector-effect: non-scaling-stroke`), round ends, no fill, in the text's
color. No icon library. An icon is decorative (`aria-hidden`): the control around it carries the
name, or a word beside it does. A glyph or an emoji never stands in for one.

### Session rows

A row of the sessions list: the title and the status badge, then the repos the session touched as
chips on Fill (primary first, an eye for read only and a pencil for edited in place, "+N" naming the
rest in its title), the runner and the age on the right. The queue note and the linked issues take
a line of their own, under, so the repos keep their room. Beside the row, like the issue it started
from, a pull request chip: the icon and the count in GitHub's color of the most urgent state (open while
any is open, draft when all in play are drafts, merged or closed when all are; Pencil when they
are over in mixed states), a dot in Danger for failing checks or in Attention for requested
changes, its name saying both ("5 pull requests, checks failing"). It opens the card:
one entry per pull request, the title on the first line, then the state with its icon and word,
one short word for checks or review ("CI failing", "Changes asked"), `owner/repo` in mono (the part
that gives way), `#number`, and `+added −removed` in Success and Danger on the right.

### Repo strip

Under the session's title: one entry per repo, in a 6 px hairline box. An entry is a button that
scopes the Changes, Files and Terminal panels to that repo (kept in the address as `?repo=<name>`):
a home icon for the primary repo, the name, the mode mark, the branch in mono, `+added −removed`,
and beside the button the pull request in short (state icon, number, state word, checks word).
The pull request chip is a button: it opens the pull request in full (title, the link
to it, state, checks and review as badges, when it last changed). Under the strip, one delivery
row holds the only action that ships (Open or Update pull requests: the server ships every
changed repo at once), the pull requests summed up in one line, when they last changed, Refresh,
and "Send back to the agent" when a check failed or changes were requested.
"All repos" comes first and clears the scope; the chosen entry is filled with `accent-soft` under a
Violet edge. "Attach repo" ends the strip. With one repo there is nothing to choose: the entry is
shown, not pressable. On a phone the strip folds into one control naming the scope, which opens the
same entries as a sheet.

### Popovers and sheets

A button that opens a small modal dialog (`Popover.tsx`): on a desk a Surface panel under its
button with a hairline and a shadow (it floats), on a phone a sheet along the bottom over a dimmed
page. A header names it and has Close; the focus goes to its first control, stays inside, and
returns to the button on Escape, Close or a tap outside. A popover that previews (the pull request
card) also opens on a desk when the pointer rests on its button or the keyboard reaches it: not
modal, the focus left where it is, open while the pointer is over the button or the panel, closed
by Escape, a click elsewhere or the focus leaving; a click makes it the usual modal one.

### Composer

The home page: a centered column of at most 672 px under the question "What should the agent work
on?" (a desk; on a phone the column is under the sessions list). One card on Surface with an Edge
border holds the prompt (no field edge of its own: the card takes the focus ring), then a row of
pills, then Start (primary, with its Ctrl ↵ hint on a desk). A pill is a full-radius hairline
button: an icon, its name in Pencil, what is chosen in Ink, a chevron; open, it is filled with
`accent-soft` under a Violet edge. Each opens its choice as a popover (a sheet on a phone): Repos,
Issues, Workflow, Runner, Model, Permissions; the fields stay in the page while closed, so what was
chosen holds. On a phone the pills are one row that scrolls sideways.

### Transcript cards

Tool calls are bordered Surface rows with a mono kind chip, a mono summary and a status badge;
permission requests and questions are Attention cards with their actions on the right; the user's
messages sit on `accent-soft`.

## Do's and Don'ts

### Do:

- **Do** take every color from a token, with a dark and a light value.
- **Do** keep text at 4.5:1 or more on its surface in both themes, and field edges at 3:1.
- **Do** pair every status color with its word, and every GitHub state with its icon and word.
- **Do** keep targets at 44 px and form text at 16 px on touch screens.
- **Do** use mono for machine-made strings and Inter for everything else.

### Don't:

- **Don't** hard-code a color in a component, an SVG attribute or a JavaScript theme object.
- **Don't** add a second accent, gradients, glows, or shadows on things at rest.
- **Don't** fill anything with a GitHub state color: the done purple is an icon and a word.
- **Don't** fetch fonts or scripts from a third party: the CSP allows the app's origin only.
- **Don't** use cezar's logo, name or brand face (Chakra Petch).
- **Don't** animate without a state change behind it, and honor reduced motion.
