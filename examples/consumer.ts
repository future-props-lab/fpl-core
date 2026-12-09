/** A consumer depends only on dsh-core's published API. */
import type {} from "@dsh-plugin-fpl/dsh-core";
import type { Context } from "@deepseek-ai/cordis";
export const inject = ["dshCore"];
export function apply(ctx: Context) {
  ctx.effect(() =>
    ctx.dshCore.registerApplication({
      id: "example-notes",
      name: "Example notes",
      tools: [
        {
          name: "read_note",
          description: "Read the example note",
          inputSchema: {
            type: "object",
            properties: {},
            additionalProperties: false,
          },
          async execute() {
            return {
              text: "An application calls its own public backend and embedded Core.",
            };
          },
        },
      ],
    }),
  );
}
