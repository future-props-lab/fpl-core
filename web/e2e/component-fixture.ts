import { mkdir, mkdtemp, rm, writeFile } from "node:fs/promises";
import { dirname, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { createServer, normalizePath, type ViteDevServer } from "vite";

/** A real browser component entry. Tests explicitly supply their dependency doubles. */
export async function startComponentFixture(name: string, source: string) {
  const web = resolve(dirname(fileURLToPath(import.meta.url)), "..");
  const parent = resolve(web, ".local/component-tests");
  await mkdir(parent, { recursive: true });
  const directory = await mkdtemp(resolve(parent, name + "-"));
  const entry = normalizePath(relative(web, resolve(directory, "index.html")));
  let server: ViteDevServer | undefined;
  const close = async () => {
    try {
      await server?.close();
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  };
  try {
    await writeFile(
      resolve(directory, "index.html"),
      '<div id="root"></div><script type="module" src="./main.tsx"></script>',
    );
    await writeFile(resolve(directory, "main.tsx"), source);
    // Hidden fixture entries are skipped by Vite's default HTML scan. Each
    // fixture needs its own optimizer graph before the first browser request.
    server = await createServer({
      root: web,
      cacheDir: resolve(directory, ".vite"),
      optimizeDeps: { entries: [entry] },
      server: {
        host: "127.0.0.1",
        port: 0,
        strictPort: false,
        hmr: false,
        watch: null,
      },
    });
    await server.listen();
    const origin = server.resolvedUrls?.local[0];
    if (!origin) throw new Error("Missing local component fixture URL");
    return { url: new URL(entry, origin).href, close };
  } catch (error) {
    await close();
    throw error;
  }
}
