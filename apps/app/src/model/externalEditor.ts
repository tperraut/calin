// Opening a worktree in an editor on the user's machine. The server has no route for it yet
// (api.rs has none): this is the one place that says so, and the one place to call it later.

export type ExternalEditor = "zed" | "vscode";

export const EDITOR_NAME: Readonly<Record<ExternalEditor, string>> = {
  zed: "Zed",
  vscode: "VS Code",
};

/** Why `editor` cannot open a worktree now, or `undefined` once it can. */
export function externalEditorGap(_editor: ExternalEditor): string | undefined {
  return "not available yet";
}
