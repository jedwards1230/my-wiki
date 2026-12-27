/**
 * What wiki_show_links returns. Mirrors internal/pageview/links.go, which
 * explains the fields.
 */
export interface Links {
  path: string;
  title: string;
  description?: string;
  from: Link[];
  to: Link[];
  unread?: number;
}

export interface Link {
  path?: string;
  title: string;
  before?: string;
  words?: string;
  after?: string;
  embed?: boolean;
}

export function isLinks(value: unknown): value is Links {
  const links = value as Links | null | undefined;
  return (
    typeof links === "object" &&
    links !== null &&
    typeof links.path === "string" &&
    typeof links.title === "string" &&
    [links.from, links.to].every((side) => Array.isArray(side) && side.every((l) => typeof l?.title === "string"))
  );
}
