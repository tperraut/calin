import { useNavigate, useParams } from "@solidjs/router";
import { onSettled } from "solid-js";
import { href } from "./address";

/** `/tasks/:task/ship`: the Ship tool is gone, so an old link or bookmark opens the task's flow. */
export function RemovedToolPage() {
  const params = useParams();
  const navigate = useNavigate();
  onSettled(() => {
    navigate(href({ view: "task", task: params.task ?? "", tool: "flow", panel: "info" }), {
      replace: true,
    });
  });
  return null;
}
