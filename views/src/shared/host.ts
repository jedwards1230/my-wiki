import {
  App,
  applyDocumentTheme,
  applyHostFonts,
  applyHostStyleVariables,
  type McpUiHostContext,
} from "@modelcontextprotocol/ext-apps";
import { textOf, type ToolResult } from "./result.ts";

/** What an app may ask of the client it runs in. */
export interface Host {
  /** Calls one of this server's tools. Absent when the client doesn't allow it. */
  callTool?(name: string, args: Record<string, unknown>): Promise<ToolResult>;
  /** Asks the client to open a web address. Absent when it can't. */
  openLink?(url: string): Promise<void>;
}

export interface Handlers {
  /** The tool was called with these arguments; its result comes later. */
  input(args: Record<string, unknown>): void;
  result(result: ToolResult, host: Host): void;
  cancelled(reason: string | undefined): void;
  /** Something failed outside a tool call. Show it, never an empty frame. */
  failed(message: string): void;
}

/** Connects an app to its client. */
export async function connect(name: string, handlers: Handlers): Promise<void> {
  const app = new App({ name, version: "1.0.0" });

  // Everything is registered before connecting, or an early message is lost.
  app.ontoolinput = (params) => handlers.input(params.arguments ?? {});
  app.ontoolresult = (result) => handlers.result(result as ToolResult, hostOf(app));
  app.ontoolcancelled = (params) => handlers.cancelled(params.reason);
  app.onhostcontextchanged = applyContext;
  app.onerror = (err) => console.error(name, err);
  app.onteardown = async () => ({});

  try {
    await app.connect();
    applyContext(app.getHostContext() ?? {});
  } catch (err) {
    handlers.failed(message(err));
  }
}

function hostOf(app: App): Host {
  const can = app.getHostCapabilities();
  return {
    ...(can?.serverTools && {
      async callTool(name: string, args: Record<string, unknown>) {
        const result = (await app.callServerTool({ name, arguments: args })) as ToolResult;
        if (result.isError) throw new Error(textOf(result) || `${name} failed`);
        return result;
      },
    }),
    ...(can?.openLinks && {
      async openLink(url: string) {
        const { isError } = await app.openLink({ url });
        if (isError) throw new Error("The link was not opened");
      },
    }),
  };
}

function applyContext(ctx: McpUiHostContext): void {
  const root = document.documentElement;
  if (ctx.theme) applyDocumentTheme(ctx.theme);
  if (ctx.styles?.variables) applyHostStyleVariables(ctx.styles.variables);
  if (ctx.styles?.css?.fonts) applyHostFonts(ctx.styles.css.fonts);
  if (ctx.safeAreaInsets) {
    for (const [side, px] of Object.entries(ctx.safeAreaInsets)) {
      root.style.setProperty(`--safe-${side}`, `${px}px`);
    }
  }
  if (ctx.containerDimensions) {
    const size = ctx.containerDimensions;
    const height = "height" in size ? size.height : size.maxHeight;
    if (height) root.style.setProperty("--host-height", `${height}px`);
    else root.style.removeProperty("--host-height");
  }
}

export function message(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}
