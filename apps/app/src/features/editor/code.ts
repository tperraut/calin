// Code colours (the GapStyle palette, README "Colours"): one highlighter for the editor and the
// diff, as token classes. CodeMirror is loaded on first use, so this module is too.
import type { Language } from "@codemirror/language";
import { highlightCode, tagHighlighter, tags } from "@lezer/highlight";

/** Syntax tags → the GapStyle colour classes; what no rule names keeps the default colour. */
export const codeHighlighter = tagHighlighter([
  {
    tag: [
      tags.keyword,
      tags.controlKeyword,
      tags.definitionKeyword,
      tags.moduleKeyword,
      tags.operatorKeyword,
      tags.modifier,
      tags.self,
    ],
    class: "font-bold text-code-keyword",
  },
  {
    tag: [tags.string, tags.special(tags.string), tags.character, tags.regexp, tags.escape],
    class: "text-code-string",
  },
  { tag: [tags.number, tags.bool, tags.null, tags.atom], class: "text-code-number" },
  {
    tag: [
      tags.typeName,
      tags.className,
      tags.namespace,
      tags.tagName,
      tags.standard(tags.typeName),
    ],
    class: "text-code-type",
  },
  {
    tag: [
      tags.function(tags.variableName),
      tags.function(tags.propertyName),
      tags.function(tags.definition(tags.variableName)),
      tags.macroName,
    ],
    class: "text-code-function",
  },
  {
    tag: [tags.definition(tags.variableName), tags.local(tags.variableName), tags.variableName],
    class: "text-code-local",
  },
  { tag: [tags.attributeName, tags.labelName], class: "text-code-parameter" },
  {
    tag: [tags.comment, tags.lineComment, tags.blockComment, tags.docComment],
    class: "text-code-comment",
  },
]);

/** A piece of a line and its colour class ("" for the default colour). */
export type CodeToken = { text: string; class: string };

/** Each line of `text` as coloured pieces; plain pieces when there is no grammar. */
export function highlightLines(text: string, language: Language | undefined): CodeToken[][] {
  const plain = () => text.split("\n").map((line) => [{ text: line, class: "" }]);
  if (language === undefined) return plain();
  try {
    const lines: CodeToken[][] = [[]];
    highlightCode(
      text,
      language.parser.parse(text),
      codeHighlighter,
      (piece, classes) => lines[lines.length - 1].push({ text: piece, class: classes }),
      () => lines.push([]),
    );
    return lines;
  } catch {
    // A grammar that fails on this text still leaves it readable.
    return plain();
  }
}
