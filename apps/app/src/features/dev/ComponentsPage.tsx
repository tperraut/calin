import type { JSX } from "@solidjs/web";
import { createSignal, For } from "solid-js";
import { Button } from "../../ui/Button";
import { Chip } from "../../ui/Chip";
import { CiTag } from "../../ui/CiTag";
import { Dialog } from "../../ui/Dialog";
import { Failure } from "../../ui/Failure";
import { Card, Choice, Field } from "../../ui/Form";
import { Icon } from "../../ui/Icon";
import { IconButton } from "../../ui/IconButton";
import { iconNames } from "../../ui/icons";
import { Popover } from "../../ui/Popover";
import { Row } from "../../ui/Row";
import { Section } from "../../ui/Section";
import { StateIcon } from "../../ui/StateIcon";
import { STATE_LOOK, TASK_STATES } from "../../ui/states";
import { SubSection } from "../../ui/SubSection";
import { Tabs } from "../../ui/Tabs";

function Sample(props: { title: string; children: JSX.Element }) {
  return (
    <section class="flex flex-col gap-3">
      <h2 class="m-0 text-title font-semibold">{props.title}</h2>
      <div class="flex flex-wrap items-start gap-4 rounded-box border border-line bg-panel p-4">
        {props.children}
      </div>
    </section>
  );
}

function Labelled(props: { label: string; children: JSX.Element }) {
  return (
    <div class="flex flex-col items-start gap-2">
      <span class="text-label text-muted">{props.label}</span>
      {props.children}
    </div>
  );
}

/** Every base component in every state, to check them by eye and against the prototypes. */
export default function ComponentsPage() {
  const [sectionOpen, setSectionOpen] = createSignal(true);
  const [subOpen, setSubOpen] = createSignal(true);
  const [tab, setTab] = createSignal("info");
  const [popover, setPopover] = createSignal(false);
  const [dialog, setDialog] = createSignal(false);
  const [effort, setEffort] = createSignal("high");
  let popoverAnchor: HTMLButtonElement | undefined;

  return (
    <main class="flex min-h-full flex-col gap-6 overflow-y-auto p-4 desk:p-6">
      <h1 class="m-0 text-heading font-semibold">Components</h1>

      <Sample title="Icons (Material Symbols, outlined 400)">
        <For each={iconNames}>
          {(name) => (
            <span class="flex w-24 flex-col items-center gap-1 text-label text-muted">
              <Icon name={name} size={20} />
              {name}
            </span>
          )}
        </For>
      </Sample>

      <Sample title="StateIcon">
        <For each={TASK_STATES}>
          {(state) => (
            <span class="flex items-center gap-2" style={{ color: STATE_LOOK[state].color }}>
              <StateIcon state={state} />
              {STATE_LOOK[state].label}
            </span>
          )}
        </For>
      </Sample>

      <Sample title="IconButton and Tooltip (hover, keyboard focus, long press)">
        <Labelled label="plain">
          <IconButton icon="settings" label="Settings" />
        </Labelled>
        <Labelled label="boxed">
          <IconButton icon="newTask" label="New task" shortcut="ALT N" variant="boxed" />
        </Labelled>
        <Labelled label="large">
          <IconButton icon="attach" label="Attach a file" variant="large" />
        </Labelled>
        <Labelled label="primary">
          <IconButton icon="send" label="Send" shortcut="CTRL ENTER" variant="primary" />
        </Labelled>
        <Labelled label="pressed">
          <IconButton icon="pin" label="Unpin" pressed />
        </Labelled>
        <Labelled label="disabled">
          <IconButton icon="archive" label="Archive" disabled />
        </Labelled>
        <Labelled label="with a count">
          <IconButton icon="pullRequest" label="Pull requests">
            3
          </IconButton>
        </Labelled>
        <Labelled label="link">
          <IconButton icon="search" label="Search" shortcut="CTRL K" href="/dev/components" />
        </Labelled>
        <Labelled label="brand marks">
          <span class="flex gap-2">
            <IconButton icon="zed" label="Open in Zed" variant="boxed" />
            <IconButton icon="vscode" label="Open in VS Code" variant="boxed" />
          </span>
        </Labelled>
      </Sample>

      <Sample title="Button">
        <Button>Default</Button>
        <Button variant="primary">Primary</Button>
        <Button selected>Selected</Button>
        <Button size="small">Small</Button>
        <Button disabled>Disabled</Button>
        <Button variant="primary" disabled>
          Primary disabled
        </Button>
      </Sample>

      <Sample title="Chip and CiTag">
        <Chip>feature</Chip>
        <Chip color="var(--c-gh-open)">Open</Chip>
        <Chip color="var(--c-gh-draft)">Draft</Chip>
        <Chip color="var(--c-gh-merged)">Merged</Chip>
        <Chip color="var(--c-gh-closed)">Closed</Chip>
        <Chip color="var(--c-state-question)">Question</Chip>
        <CiTag state="passing" />
        <CiTag state="failing" />
        <CiTag state="pending" />
      </Sample>

      <Sample title="Section, SubSection and Row">
        <div class="w-70 bg-panel">
          <Section
            title="Current tasks"
            count={4}
            open={sectionOpen()}
            onToggle={() => setSectionOpen((was) => !was)}
          >
            <SubSection
              title="Needs you"
              count={2}
              dot={{ color: "var(--c-state-question)", label: "Something waits for you" }}
              open={subOpen()}
              onToggle={() => setSubOpen((was) => !was)}
            >
              <Row href="/dev/components" selected>
                Selected link row
              </Row>
              <Row onClick={() => undefined}>Button row</Row>
            </SubSection>
            <SubSection title="Archived" count={14} open={false} onToggle={() => undefined}>
              <Row>Hidden</Row>
            </SubSection>
          </Section>
          <Section title="Folded" count={3} open={false} onToggle={() => undefined}>
            <Row>Hidden</Row>
          </Section>
          <Section title="Not foldable" count="5 · ≈ $1.84">
            <Row>Plain row</Row>
          </Section>
        </div>
      </Sample>

      <Sample title="Tabs">
        <div class="flex flex-col gap-4">
          <Tabs
            label="Text tabs"
            selected={tab()}
            onSelect={setTab}
            class="border-b border-line"
            items={[
              { id: "info", label: "Info" },
              {
                id: "changes",
                label: "Changes",
                extra: (
                  <span class="flex gap-1">
                    <span class="text-done">+278</span>
                    <span class="text-error">−22</span>
                  </span>
                ),
              },
              { id: "files", label: "Files" },
              { id: "agents", label: "Agents" },
            ]}
          />
          <Tabs
            label="Icon tabs"
            selected="flow"
            items={[
              {
                id: "flow",
                label: "Flow",
                icon: "flow",
                tooltip: "Flow: the agents and their messages",
              },
              { id: "changes", label: "Changes", icon: "changes", tooltip: "Changes · ALT C" },
              {
                id: "ship",
                label: "Ship",
                icon: "ship",
                tooltip: "Ship: ready, review, merge, deploy · ALT S",
              },
              { id: "terminal", label: "Terminal", icon: "terminal", tooltip: "Terminal · ALT T" },
              { id: "editor", label: "Editor", icon: "editor" },
              { id: "artifacts", label: "Artifacts", icon: "artifacts" },
            ]}
          />
        </div>
      </Sample>

      <Sample title="Card, Field, Choice and Failure">
        <div class="w-full max-w-160">
          <Card title="Planner" count="mock">
            <Field label="Effort" hint="How hard the planner thinks before it answers.">
              <Choice
                label="Effort"
                value={effort()}
                onChange={setEffort}
                options={[
                  { value: "low", label: "low" },
                  { value: "high", label: "high" },
                  { value: "xhigh", label: "xhigh", disabled: true },
                ]}
              />
              <Failure message="Could not read the runners: Cannot reach the server" />
            </Field>
          </Card>
        </div>
      </Sample>

      <Sample title="Popover and Dialog">
        <button
          type="button"
          ref={(element) => (popoverAnchor = element)}
          class="rounded-box border border-line px-3 py-1"
          onClick={() => setPopover((was) => !was)}
        >
          Open a popover to the right
        </button>
        <Popover
          open={popover()}
          anchor={popoverAnchor}
          placement="right"
          label="Task details"
          onClose={() => setPopover(false)}
        >
          <strong class="text-body">Export invoices as PDF</strong>
          <span class="flex items-start gap-2">
            <StateIcon state="question" />
            Needs you: reviewer asks whether to refuse an invoice above 200 lines.
          </span>
        </Popover>
        <Button onClick={() => setDialog(true)}>Open a dialog</Button>
        <Dialog open={dialog()} label="Archive this task?" onClose={() => setDialog(false)}>
          <h2 class="m-0 text-title font-semibold">Archive this task?</h2>
          <p class="m-0 text-muted">It leaves the list. Unarchive it from Archived.</p>
          <div class="flex justify-end gap-2">
            <Button onClick={() => setDialog(false)}>Cancel</Button>
            <Button variant="primary" onClick={() => setDialog(false)}>
              Archive
            </Button>
          </div>
        </Dialog>
      </Sample>
    </main>
  );
}
