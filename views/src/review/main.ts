import { start } from "../shared/start.ts";
import { stateCard } from "../shared/states.ts";
import { isEdits } from "./edits.ts";
import { review } from "./review.ts";
import "./review.css";

start({
  name: "review",
  loading: "Looking at the changes…",
  failed: "These changes can't be shown.",
  accepts: isEdits,
  draw: (edits, host, args) =>
    edits.changes.length ? review(edits, host, args) : stateCard("The page is the same as before the edit."),
});
