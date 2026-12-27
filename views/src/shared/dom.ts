/** An attribute value; null, undefined and false leave the attribute out. */
type Attr = string | number | boolean | null | undefined;
export type Kid = Node | string | null | undefined | false;

/**
 * Creates an element. Strings become text nodes, so wiki content passed as a
 * child is never parsed as HTML. The tag and attribute names must come from this
 * code, not from data.
 */
export function el<K extends keyof HTMLElementTagNameMap>(
  tag: K,
  attrs: Record<string, Attr> = {},
  ...kids: Kid[]
): HTMLElementTagNameMap[K] {
  const node = document.createElement(tag);
  setAttrs(node, attrs);
  for (const kid of kids) {
    if (kid) node.append(kid);
  }
  return node;
}

/** The way back to an earlier view, at the top left of a card. */
export function backButton(name: string, act: () => void): HTMLButtonElement {
  const button = el("button", { class: "back", type: "button" }, `‹ Back to ${name}`);
  button.addEventListener("click", act);
  return button;
}

/** A 16-pixel line icon that takes the colour of the text around it. */
export function icon(path: string): SVGSVGElement {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  setAttrs(svg, { width: 16, height: 16, viewBox: "0 0 16 16", "aria-hidden": "true" });
  const line = document.createElementNS(ns, "path");
  setAttrs(line, { d: path, fill: "none", stroke: "currentColor", "stroke-width": 1.6 });
  svg.append(line);
  return svg;
}

function setAttrs(node: Element, attrs: Record<string, Attr>): void {
  for (const [name, value] of Object.entries(attrs)) {
    if (value === null || value === undefined || value === false) continue;
    node.setAttribute(name, value === true ? "" : String(value));
  }
}
