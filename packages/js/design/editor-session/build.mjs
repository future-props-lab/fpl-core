import { resolve } from "node:path";
import { realpathSync } from "node:fs";
import { createHash, randomUUID } from "node:crypto";
const stripMeta = (html) =>
  html.replace(
    /<meta\s+name="fpl-application-(?:build|id)"\s+content="[^"]*"\s*\/?\s*>/g,
    "",
  );
export function applicationBuildFingerprint(bundle) {
  const hash = createHash("sha256");
  for (const name of Object.keys(bundle).sort()) {
    const item = bundle[name];
    hash.update(name);
    hash.update("\0");
    const value = item.type === "chunk" ? item.code : item.source;
    hash.update(name.endsWith(".html") ? stripMeta(String(value)) : value);
    hash.update("\0");
  }
  return hash.digest("hex").slice(0, 24);
}
function tagged(html, application, build) {
  const tags = `<meta name="fpl-application-id" content="${application}"><meta name="fpl-application-build" content="${build}">`;
  const source = stripMeta(html);
  return /<\/head>/i.test(source)
    ? source.replace(/<\/head>/i, tags + "</head>")
    : tags + source;
}
/** Content-based version metadata: no Git dependency, credentials or environment paths. */
export function applicationBuild({ application }) {
  if (!/^[a-z0-9_-]+$/.test(application)) throw Error("Invalid application ID");
  const development = "dev-" + randomUUID();
  return {
    name: "fpl-application-build",
    transformIndexHtml: {
      order: "post",
      handler(html, context) {
        return context.server ? tagged(html, application, development) : html;
      },
    },
    generateBundle: {
      order: "post",
      handler(_options, bundle) {
        const build = applicationBuildFingerprint(bundle);
        for (const item of Object.values(bundle))
          if (item.type === "asset" && item.fileName.endsWith(".html"))
            item.source = tagged(String(item.source), application, build);
      },
    },
  };
}

export const designSources = {
  "@fpl/file-picker": "packages/js/design/file-picker/src/index.tsx",
  "@fpl/editor-session": "packages/js/design/editor-session/src/index.ts",
};

/** Bind public Core UI exports to the selected current source tree in Vite dev. */
export function coreUISource({ root }) {
  const core = realpathSync(resolve(root));
  const sources = {
    ...designSources,
    "@fpl/core-ui": "web/src/embedded.tsx",
    "@fpl/core-ui/model-input": "packages/js/core-ui/model-input.ts",
    "@fpl/core-ui/lifecycle": "web/src/shared/lifecycle/index.ts",
    "@fpl/core-ui/auth": "web/src/shared/auth/index.ts",
    "@fpl/core-ui/assistant-ui": "web/src/features/assistant/ui/index.ts",
    "@fpl/core-ui/assistant-model": "web/src/features/assistant/model/index.ts",
    "@fpl/core-ui/shell.css": "web/src/shared/shell/style.css",
    "@fpl/core-ui/shell": "web/src/shared/shell/index.ts",
    "@fpl/core-ui/files": designSources["@fpl/file-picker"],
    "@fpl/core-ui/style.css": "web/src/app/styles.css",
  };
  const rewrite = (code) =>
    code.replace(
      /(['"])@(app|features|shared|platform|generated)\//g,
      (_match, quote, part) => `${quote}${core}/web/src/${part}/`,
    );
  return {
    name: "fpl-core-ui-source",
    apply: "serve",
    enforce: "pre",
    config(config) {
      const configured = config.resolve?.alias || [];
      const aliases = Array.isArray(configured)
        ? configured
        : Object.entries(configured).map(([find, replacement]) => ({
            find,
            replacement,
          }));
      config.resolve ||= {};
      // This provider owns these public exports. Product/private aliases keep their own scope.
      config.resolve.alias = aliases.filter(
        ({ find }) =>
          typeof find !== "string" ||
          (!Object.hasOwn(designSources, find) && find !== "@fpl/core-ui" && !find.startsWith("@fpl/core-ui/")),
      );
      return {
        resolve: {
          alias: [
            ...Object.entries(sources).map(([name, path]) => ({
              find: new RegExp(
                "^" + name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "$",
              ),
              replacement: resolve(core, path),
            })),
            {
              find: /^@fpl\/core-ui\/assistant-styles\/(.*)$/,
              replacement:
                resolve(core, "web/src/features/assistant/ui") + "/$1",
            },
          ],
          dedupe: ["react", "react-dom", "@tanstack/react-query", "@fpl/navigation"],
        },
        server: {
          fs: {
            allow: [
              ...(config.server?.fs?.allow || []),
              config.root || process.cwd(),
              core,
            ],
          },
        },
        optimizeDeps: {
          esbuildOptions: {
            plugins: [
              {
                name: "fpl-core-ui-source",
                setup(build) {
                  build.onLoad(
                    { filter: /\.[cm]?[jt]sx?$/ },
                    async ({ path }) => {
                      if (!path.startsWith(core + "/web/src/")) return;
                      const { readFile } = await import("node:fs/promises");
                      return {
                        contents: rewrite(await readFile(path, "utf8")),
                        loader: path.endsWith("tsx")
                          ? "tsx"
                          : path.endsWith("ts")
                            ? "ts"
                            : "jsx",
                      };
                    },
                  );
                },
              },
            ],
          },
        },
      };
    },
    transform(code, id) {
      if (id.startsWith(core + "/web/src/")) return rewrite(code);
    },
  };
}
