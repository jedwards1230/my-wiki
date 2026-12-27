/**
 * What a person reads when a tool call fails. The server's own message is
 * written for the model: it names tools, fields and paths. The patterns match
 * errors from internal/service, which its tests pin.
 */
const KNOWN: [RegExp, string][] = [
  [/page not found|is a directory, not a page/, "There is no such page in the wiki."],
  [/the page has changed since this edit/, "The page has changed since this edit, so it can't be shown."],
  [/find string (not found|occurs)/, "The page had changed."],
  [/frontmatter|date format/, "The page needs a title, tags and a date before it can be saved."],
];

/** One plain sentence for err, or `otherwise` when it isn't a known problem. */
export function explain(err: unknown, otherwise: string): string {
  const text = err instanceof Error ? err.message : String(err);
  return KNOWN.find(([pattern]) => pattern.test(text))?.[1] ?? otherwise;
}
