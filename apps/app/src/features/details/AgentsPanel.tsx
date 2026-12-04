// The right panel's Agents tab: the task's team, one row per agent.
import { Placeholder } from "../../ui/Placeholder";

/** The right panel's Agents tab (`?panel=agents`). */
export function AgentsPanel(props: { task: string }) {
  return <Placeholder title={`Agents of task ${props.task}`} lot="Flow graph" />;
}
