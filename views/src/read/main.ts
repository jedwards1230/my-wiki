import { isPage } from "../shared/page.ts";
import { start } from "../shared/start.ts";
import { reader } from "./reader.ts";
import "./read.css";

start({
  name: "read",
  loading: "Opening the page…",
  failed: "This page couldn't be opened.",
  accepts: isPage,
  draw: (page, host) => reader(page, host),
});
