// The right panel's Agents tab: the task's team, one row per agent, each opening its
// conversation (README "Decisions": the user opens an agent from the graph or from here).
import { counted } from "@calin/client/words";
import { For, Show } from "solid-js";
import { href } from "../../app/address";
import { formatCost } from "../../app/usage";
import { useAddress } from "../../app/useAddress";
import { Row } from "../../ui/Row";
import { Section } from "../../ui/Section";
import { StateIcon, StateLabel } from "../../ui/StateIcon";
import { ActivityText, useActivity } from "../flow/ActivityLine";
import { ContextRing } from "../flow/ContextUsage";
import { agentColor, runsOn, type FlowAgent } from "../flow/team";
import { useTeam, type TeamData } from "../flow/useTeam";

/** The team as rows, each a link to its agent's conversation. */
export function AgentList(props: { task: string; team: TeamData }) {
  const address = useAddress();
  const team = {
    model: () => props.team.model(),
    problem: () => props.team.problem(),
    loaded: () => props.team.loaded(),
  };
  const opened = () => {
    const here = address();
    return here.view === "task" ? here.agent : undefined;
  };
  const agentHref = (agent: FlowAgent) => {
    const here = address();
    return here.view === "task"
      ? href({ ...here, tool: "flow", agent: agent.agentId })
      : href({
          view: "task",
          task: props.task,
          tool: "flow",
          panel: "agents",
          agent: agent.agentId,
        });
  };
  const cost = () => team.model().agents.reduce((sum, agent) => sum + agent.cost, 0);
  return (
    <>
      <Section
        title="Agents"
        count={
          team.model().agents.length > 0
            ? `${team.model().agents.length} · ≈ ${formatCost(cost())}`
            : undefined
        }
      >
        <Show when={team.problem()}>
          {(text) => (
            <Row>
              <span role="alert" class="text-small text-error">
                Could not read the team: {text()}
              </span>
            </Row>
          )}
        </Show>
        <For
          each={team.model().agents}
          fallback={
            <Row>
              <span class="text-muted">
                {team.loaded() ? "No agent yet." : "Reading the team…"}
              </span>
            </Row>
          }
        >
          {(agent) => {
            const activity = useActivity(() => agent);
            return (
              <Row
                href={agent.agentId === undefined ? undefined : agentHref(agent)}
                selected={agent.agentId !== undefined && agent.agentId === opened()}
                class="flex-col items-stretch gap-1"
              >
                <span class="flex min-w-0 items-center gap-2">
                  <span
                    class="inline-block size-2 flex-none rounded-full"
                    style={{ background: agentColor(agent) }}
                  />
                  <span class="min-w-0 flex-1 font-medium break-words">{agent.name}</span>
                  <Show
                    when={
                      agent.agentId === undefined ? undefined : props.team.contexts()[agent.agentId]
                    }
                  >
                    {(usage) => <ContextRing usage={usage()} />}
                  </Show>
                  <StateIcon state={agent.state} />
                  <StateLabel state={agent.state} class="flex-none text-small" />
                </span>
                <Show when={agent.role !== undefined}>
                  <span class="pl-4 text-small break-words text-muted">{agent.title}</span>
                </Show>
                <ActivityText line={activity.line()} class="pl-4 text-small" />
                <span class="pl-4 text-small text-muted">
                  {runsOn(agent)} · {counted(agent.messages, "message", "messages")} ·{" "}
                  {formatCost(agent.cost)}
                </span>
              </Row>
            );
          }}
        </For>
      </Section>
      <p class="m-0 px-4 py-2 text-small text-muted">Select an agent to open its conversation.</p>
    </>
  );
}

/** The right panel's Agents tab (`?panel=agents`). */
export function AgentsPanel(props: { task: string }) {
  const team = useTeam(() => props.task);
  return (
    <div class="py-1">
      <AgentList task={props.task} team={team} />
    </div>
  );
}
