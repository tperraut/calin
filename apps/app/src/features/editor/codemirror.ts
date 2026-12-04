// The one module that builds a CodeMirror editor; it is loaded with the first open file.
import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands";
import { bracketMatching, indentOnInput, syntaxHighlighting } from "@codemirror/language";
import { highlightSelectionMatches, search, searchKeymap } from "@codemirror/search";
import { Annotation, Compartment, EditorState, Transaction } from "@codemirror/state";
import {
  drawSelection,
  EditorView,
  highlightActiveLine,
  highlightActiveLineGutter,
  keymap,
  lineNumbers,
} from "@codemirror/view";
import { minimalChange } from "@calin/client/text";
import { codeHighlighter } from "./code";
import { loadLanguage } from "./languages";

export type EditorOptions = {
  /** The editor's accessible name. */
  label: string;
  /** Decides the grammar, by file name. */
  path: string;
  text: string;
  readOnly: boolean;
  /** Long lines wrap (the phone's narrow column) instead of scrolling. */
  wrap: boolean;
  /** The user edited the text; not called for `setText`. */
  onChange: (text: string) => void;
  /** Ctrl/Cmd+S. */
  onSave: () => void;
};

export type EditorHandle = {
  /** Replaces the text from outside (a reload from disk); the caret stays where it can. */
  setText(text: string): void;
  focus(): void;
  destroy(): void;
};

// Colours are the tokens (tokens.css): the GapStyle palette on the code background.
const theme = EditorView.theme(
  {
    "&": {
      height: "100%",
      color: "var(--c-code-default)",
      backgroundColor: "var(--c-panel)",
      fontSize: "var(--t-mono)",
    },
    ".cm-scroller": { fontFamily: "var(--font-mono)", lineHeight: "20px" },
    ".cm-content": { caretColor: "var(--c-text)", padding: "12px 0" },
    ".cm-content:focus-visible": { outline: "none" },
    // On a phone a long word breaks too: the page never scrolls sideways.
    ".cm-lineWrapping": { wordBreak: "break-all" },
    ".cm-cursor, .cm-dropCursor": { borderLeftColor: "var(--c-text)" },
    "&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection":
      { backgroundColor: "var(--c-selected)" },
    ".cm-gutters": {
      backgroundColor: "var(--c-panel)",
      color: "var(--c-code-comment)",
      border: "none",
    },
    ".cm-lineNumbers .cm-gutterElement": { padding: "0 12px 0 16px" },
    ".cm-activeLine": { backgroundColor: "var(--c-card)" },
    ".cm-activeLineGutter": { backgroundColor: "var(--c-card)", color: "var(--c-text)" },
    ".cm-selectionMatch": { backgroundColor: "var(--c-accent-soft)" },
    ".cm-searchMatch": { backgroundColor: "var(--c-accent-soft)" },
    "&.cm-focused .cm-matchingBracket": { outline: "1px solid var(--c-border)" },
    ".cm-panels": { backgroundColor: "var(--c-card)", color: "var(--c-text)" },
  },
  { dark: true },
);

const external = Annotation.define<boolean>();

export function createEditor(parent: HTMLElement, options: EditorOptions): EditorHandle {
  const language = new Compartment();
  let destroyed = false;
  const view = new EditorView({
    parent,
    state: EditorState.create({
      doc: options.text,
      extensions: [
        lineNumbers(),
        highlightActiveLineGutter(),
        highlightActiveLine(),
        history(),
        drawSelection(),
        indentOnInput(),
        bracketMatching(),
        highlightSelectionMatches(),
        search({ top: true }),
        keymap.of([
          {
            key: "Mod-s",
            preventDefault: true,
            run: () => {
              options.onSave();
              return true;
            },
          },
          ...defaultKeymap,
          ...historyKeymap,
          ...searchKeymap,
          indentWithTab,
        ]),
        EditorView.contentAttributes.of({
          "aria-label": options.label,
          // Tab indents here, so the way out has to be said.
          "aria-description": "Press Escape, then Tab, to leave the editor.",
        }),
        EditorView.updateListener.of((update) => {
          if (!update.docChanged) return;
          if (update.transactions.some((transaction) => transaction.annotation(external))) return;
          options.onChange(update.state.doc.toString());
        }),
        EditorState.readOnly.of(options.readOnly),
        options.wrap ? EditorView.lineWrapping : [],
        theme,
        syntaxHighlighting(codeHighlighter),
        language.of([]),
      ],
    }),
  });
  void loadLanguage(options.path).then((grammar) => {
    if (!destroyed && grammar !== undefined)
      view.dispatch({ effects: language.reconfigure(grammar) });
  });
  return {
    setText(text) {
      const change = minimalChange(view.state.doc.toString(), text);
      if (change === undefined) return;
      view.dispatch({
        changes: change,
        // Not the user's edit: it neither marks the file edited nor joins the undo history.
        annotations: [external.of(true), Transaction.addToHistory.of(false)],
      });
    },
    focus: () => view.focus(),
    destroy() {
      destroyed = true;
      view.destroy();
    },
  };
}
