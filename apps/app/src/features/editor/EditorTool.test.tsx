import { HttpError, type Api } from "@calin/client/api/http";
import type { FileContent } from "@calin/client/gen/FileContent";
import type { TreeEntry } from "@calin/client/gen/TreeEntry";
import { makeDetail, makeSession, makeSessionRepo } from "@calin/client/testing/fixtures";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, until } from "../../test/app";
import { find, settle } from "../../test/render";
import type { EditorOptions } from "./codemirror";
import { CHANGED_ON_DISK } from "./buffers";

// CodeMirror measures text to lay out, which happy-dom cannot: a stand-in keeps what it is given.
const editors: { options: EditorOptions; text: string }[] = [];
vi.mock("./codemirror", () => ({
  createEditor: (_parent: HTMLElement, options: EditorOptions) => {
    const editor = { options, text: options.text };
    editors.push(editor);
    return {
      setText: (text: string) => {
        editor.text = text;
      },
      focus: () => undefined,
      destroy: () => undefined,
    };
  },
}));

const entry = (path: string, kind: TreeEntry["kind"] = "file"): TreeEntry => ({
  name: path.slice(path.lastIndexOf("/") + 1),
  path,
  kind,
  size: kind === "file" ? 10 : null,
  ignored: false,
});

const content = (text: string, hash: string): FileContent => ({
  path: "src/main.rs",
  text,
  binary: false,
  too_large: false,
  size: text.length,
  hash,
});

const button = (host: HTMLElement, name: string) =>
  [...host.querySelectorAll<HTMLButtonElement>("main button")].find(
    (element) => element.textContent === name,
  ) as HTMLButtonElement;

async function mountEditor(options: { api: Partial<Api> }, file = "api%2Fsrc%2Fmain.rs") {
  editors.length = 0;
  return mountApp(`/tasks/t1/editor?file=${file}`, {
    sessions: [makeSession("t1")],
    api: options.api,
  });
}

const routes = (writeFile: () => Promise<FileContent>) => ({
  api: {
    getSession: () =>
      Promise.resolve(makeDetail(makeSession("t1"), [makeSessionRepo("r1", { name: "api" })])),
    getChanges: () => Promise.resolve([]),
    listTree: (_id: string, _repo: string, path: string) =>
      Promise.resolve(path === "" ? [entry("src", "dir")] : [entry("src/main.rs")]),
    readFile: vi.fn(() => Promise.resolve(content("fn main() {}\n", "h1"))),
    writeFile: vi.fn(writeFile),
  },
});

describe("the Editor tool", () => {
  it("uses the Changes panel comparison for file markers without reopening the buffer", async () => {
    const r = routes(() => Promise.resolve(content("", "h2")));
    const { host } = await mountApp("/tasks/t1/editor?panel=changes&file=api%2Fsrc%2Fmain.rs", {
      sessions: [makeSession("t1")],
      api: {
        ...r.api,
        listBranches: () => Promise.resolve(["dev"]),
        getChanges: (_id, targets) =>
          Promise.resolve([
            {
              session_repo_id: "r1",
              name: "api",
              branch: "calin/task",
              base_ref: "abc",
              target: targets?.r1,
              added: targets?.r1 ? 1 : 0,
              removed: 0,
              files: targets?.r1
                ? [
                    {
                      path: "src/main.rs",
                      old_path: null,
                      status: "added",
                      added: 1,
                      removed: 0,
                      binary: false,
                    },
                  ]
                : [],
            },
          ]),
      },
    });
    const marked = () =>
      find(host, 'nav[aria-label="Files of the task"] [aria-current="true"]').textContent;
    await until(() => marked() === "main.rs");
    const select = find<HTMLSelectElement>(host, 'select[aria-label="Compare api against"]');
    select.value = "dev";
    select.dispatchEvent(new Event("change", { bubbles: true }));
    await until(() => marked() === "main.rsA");
    select.value = "";
    select.dispatchEvent(new Event("change", { bubbles: true }));
    await until(() => marked() === "main.rs");
    expect(r.api.readFile).toHaveBeenCalledTimes(1);
  });

  it("shows the tree with the open file's folders open, and the file in a tab", async () => {
    const { host } = await mountEditor(routes(() => Promise.resolve(content("", "h2"))));
    await until(() => editors.length === 1);
    expect(editors[0].options.path).toBe("src/main.rs");
    expect(editors[0].text).toBe("fn main() {}\n");
    expect(
      find(host, 'nav[aria-label="Files of the task"] [aria-current="true"]').textContent,
    ).toBe("main.rs");
    expect(find(host, '[role="tablist"][aria-label="Open files"]').textContent).toBe("main.rs");
    expect(find(host, "main").textContent).toContain("Saved");
  });

  it("saves with the hash the text started from", async () => {
    const r = routes(() => Promise.resolve(content("fn main() { run() }\n", "h2")));
    const { host } = await mountEditor(r);
    await until(() => editors.length === 1);
    editors[0].options.onChange("fn main() { run() }\n");
    await settle();
    expect(find(host, "main").textContent).toContain("Not saved");
    button(host, "Save").click();
    await settle();
    expect(r.api.writeFile).toHaveBeenCalledWith("t1", "r1", "src/main.rs", {
      text: "fn main() { run() }\n",
      expected_hash: "h1",
    });
    expect(find(host, "main").textContent).toContain("Saved");
  });

  it("says clearly when the file changed on disk, and reloads it on demand", async () => {
    const r = routes(() => Promise.reject(new HttpError(409, "the file changed on disk", true)));
    const { host } = await mountEditor(r);
    await until(() => editors.length === 1);
    editors[0].options.onChange("mine\n");
    editors[0].options.onSave();
    await settle();
    expect(find(host, 'main [role="alert"]').textContent).toContain(CHANGED_ON_DISK);
    r.api.readFile.mockImplementation(() => Promise.resolve(content("theirs\n", "h3")));
    button(host, "Reload from disk").click();
    await settle();
    expect(editors.at(-1)?.text).toBe("theirs\n");
    expect(host.querySelector('main [role="alert"]')).toBeNull();
  });

  it("previews a Markdown file as it is typed, saved or not", async () => {
    const r = routes(() => Promise.resolve(content("", "h2")));
    r.api.readFile.mockImplementation(() => Promise.resolve(content("# Title\n", "h1")));
    const { host } = await mountEditor(r, "api%2FREADME.md");
    await until(() => editors.length === 1);
    const preview = () => host.querySelector('[data-part="markdown-preview"]');
    const toggle = find(host, 'main button[aria-label="Preview Markdown"]');
    expect(toggle.getAttribute("aria-pressed")).toBe("false");
    expect(preview()).toBeNull();

    editors[0].options.onChange("# Draft\n");
    toggle.click();
    await settle();
    expect(toggle.getAttribute("aria-pressed")).toBe("true");
    expect(preview()?.textContent).toBe("Draft");

    toggle.click();
    await settle();
    expect(preview()).toBeNull();
  });

  it("offers no preview for a file that is not Markdown", async () => {
    const { host } = await mountEditor(routes(() => Promise.resolve(content("", "h2"))));
    await until(() => editors.length === 1);
    expect(host.querySelector('main button[aria-label="Preview Markdown"]')).toBeNull();
  });
});
