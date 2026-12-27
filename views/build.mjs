// Builds every app, one self-contained HTML file per *.html here, into the Go
// package that embeds them. vite-plugin-singlefile inlines all scripts, which
// only works with one entry per build, hence the loop.
import { readdirSync } from "node:fs";
import path from "node:path";
import { build } from "vite";
import { viteSingleFile } from "vite-plugin-singlefile";

const root = import.meta.dirname;
const watch = process.argv.includes("--watch") ? {} : null;

for (const file of readdirSync(root).filter((name) => name.endsWith(".html"))) {
  await build({
    root,
    configFile: false,
    logLevel: "warn",
    plugins: [viteSingleFile()],
    build: {
      target: "es2022",
      // New enough for light-dark(). For older browsers it is rewritten to follow
      // the computer's setting instead of the theme the client asks for.
      cssTarget: ["chrome123", "firefox120", "safari17.5"],
      watch,
      rollupOptions: { input: path.join(root, file) },
      outDir: path.join(root, "../internal/mcpserver/views"),
      emptyOutDir: false, // the Go files live there too
    },
  });
  console.log(`built ${file}`);
}
