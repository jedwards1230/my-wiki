import { Window } from "happy-dom";

/** Gives the code under test a document. For tests only. */
export function useDom(): void {
  Object.assign(globalThis, { document: new Window().document });
}
