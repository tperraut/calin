import { sessionTopic } from "@calin/client/api/socket";
import type { Attachment } from "@calin/client/gen/Attachment";
import type { EventBody } from "@calin/client/gen/EventBody";
import { createEffect, createSignal, useContext, type Accessor } from "solid-js";
import { AppDataContext } from "../../app/data";

/** The files a session's messages carried and that are still there, in the order sent. */
export function foldAttachments(
  files: readonly Attachment[],
  body: EventBody,
): readonly Attachment[] {
  if (body.type === "user_message" && body.attachments !== undefined && body.attachments.length > 0)
    return [...files, ...body.attachments];
  if (body.type === "attachments_deleted")
    return files.filter((file) => !body.attachment_ids.includes(file.id));
  return files;
}

/**
 * A task's attached files, from its session's events: replayed from the start, then live. The
 * server keeps no list of them; the log is where they are.
 */
export function useTaskAttachments(task: Accessor<string>): Accessor<readonly Attachment[]> {
  const { socket } = useContext(AppDataContext);
  const [files, setFiles] = createSignal<readonly Attachment[]>([]);
  createEffect(task, (id) => {
    let seen = 0;
    let folded: readonly Attachment[] = [];
    setFiles(folded);
    return socket.subscribe(
      sessionTopic(id),
      (msg) => {
        if (msg.op !== "event" || msg.event.seq <= seen) return;
        seen = msg.event.seq;
        const next = foldAttachments(folded, msg.event.body);
        if (next === folded) return;
        folded = next;
        setFiles(folded);
      },
      () => (seen === 0 ? undefined : seen),
    );
  });
  return files;
}
