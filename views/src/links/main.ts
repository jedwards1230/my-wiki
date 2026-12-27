import { start } from "../shared/start.ts";
import { isLinks } from "./data.ts";
import { links } from "./links.ts";
import "../read/read.css"; // for the reader that "Read page" opens
import "./links.css";

start({
  name: "links",
  loading: "Looking for links…",
  failed: "The links of this page can't be shown.",
  accepts: isLinks,
  draw: links,
});
