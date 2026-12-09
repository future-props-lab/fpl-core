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
