// The Flow lot's screens: the task's Flow tool (the graph of its agents, or one agent's
// conversation when `?agent=` names one) and the right panel's Agents tab.
import { useAddress } from "../../app/useAddress";
import { Placeholder } from "../../ui/Placeholder";

/** The Flow tool of `/tasks/:task` (and `?agent=`). */
export function FlowTool(props: { task: string }) {
  const address = useAddress();
  const agent = () => {
    const here = address();
    return here.view === "task" ? here.agent : undefined;
  };
  return (
    <Placeholder
      title={
        agent() === undefined ? `Flow of task ${props.task}` : `Conversation of agent ${agent()}`
      }
      lot="Flow graph"
    />
  );
}

/** The right panel's Agents tab (`?panel=agents`). */
export function AgentsPanel(props: { task: string }) {
  return <Placeholder title={`Agents of task ${props.task}`} lot="Flow graph" />;
}
