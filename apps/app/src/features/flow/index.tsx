// The Flow lot's screens: the task's Flow tool (the graph of its agents, or one agent's
// conversation when `?agent=` names one) and the right panel's Agents tab.
import { counted } from "@calin/client/words";
import { For, Show, useContext } from "solid-js";
import { href } from "../../app/address";
import { FormFactorContext } from "../../app/formFactor";
import { formatCost } from "../../app/usage";
import { useAddress } from "../../app/useAddress";
import { AgentConversation } from "./AgentConversation";
import { Card } from "./Blocks";
import { FlowGraph, LINK_LOOK } from "./FlowGraph";
import { LINK_KINDS, type FlowModel } from "./team";
import { useTeam } from "./useTeam";

export { AgentsPanel } from "../details/AgentsPanel";

/** What the team did so far, in one line, and what the colours of the links mean. */
function Summary(props: { model: FlowModel }) {
  const total = (pick: (agent: FlowModel["agents"][number]) => number) =>
    props.model.agents.reduce((sum, agent) => sum + pick(agent), 0);
  return (
    <div class="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-3 text-small text-muted">
      <span class="text-text">{counted(props.model.agents.length, "agent", "agents")}</span>
      <span>
        {counted(
          total((agent) => agent.messages),
          "message",
          "messages",
        )}
      </span>
      <span>
        {counted(
          total((agent) => agent.toolCalls),
          "tool call",
          "tool calls",
        )}
      </span>
      <span>≈ {formatCost(total((agent) => agent.cost))}</span>
      <span class="flex-1" />
      <For each={LINK_KINDS}>
        {(kind) => (
          <span class="flex items-center gap-1">
            <span
              class="inline-block size-2 rounded-full"
              style={{ background: LINK_LOOK[kind].color }}
            />
            {LINK_LOOK[kind].label}
          </span>
        )}
      </For>
    </div>
  );
}

/** The Flow tool of `/tasks/:task` (and `?agent=`). */
export function FlowTool(props: { task: string }) {
  const address = useAddress();
  const agent = () => {
    const here = address();
    return here.view === "task" ? here.agent : undefined;
  };
  const team = useTeam(() => props.task);
  const { desk } = useContext(FormFactorContext);
  const agentHref = (agentId: string) => {
    const here = address();
    return here.view === "task"
      ? href({ ...here, tool: "flow", agent: agentId })
      : href({ view: "task", task: props.task, tool: "flow", panel: "info", agent: agentId });
  };
  const flowHref = () => {
    const here = address();
    return here.view === "task"
      ? href({ ...here, tool: "flow", agent: undefined })
      : href({ view: "task", task: props.task, tool: "flow", panel: "info" });
  };
  return (
    <Show
      when={agent() === undefined}
      fallback={
        <AgentConversation
          agentId={agent() ?? ""}
          team={team}
          flowHref={flowHref()}
          agentHref={agentHref}
          asks={(block) => (
            <Card who="Needs you" tone="var(--c-state-question)">
              {block.kind === "question" ? block.question.text : block.request.title}
            </Card>
          )}
        />
      }
    >
      <div class="flex h-full flex-col">
        <Summary model={team.model()} />
        <Show when={team.problem()}>
          {(text) => (
            <p role="alert" class="m-0 px-4 pb-2 text-small text-error">
              Could not read the team: {text()}
            </p>
          )}
        </Show>
        <Show
          when={team.loaded()}
          fallback={<p class="m-0 px-4 py-2 text-muted">Reading the team…</p>}
        >
          <FlowGraph
            model={team.model()}
            agentHref={agentHref}
            narrow={!desk()}
            class="h-120 flex-none desk:h-auto desk:min-h-80 desk:flex-1"
          />
        </Show>
      </div>
    </Show>
  );
}
