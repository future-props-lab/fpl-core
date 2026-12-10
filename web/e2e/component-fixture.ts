import { expect } from "@playwright/test";
import { spawn } from "node:child_process";
import { mkdir, mkdtemp, rm, writeFile } from "node:fs/promises";
import { createServer } from "node:net";
import { dirname, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

/** A real browser component entry. Tests explicitly supply their dependency doubles. */
export async function startComponentFixture(name: string, source: string) {
  const web = resolve(dirname(fileURLToPath(import.meta.url)), "..");
  const parent = resolve(web, ".local/component-tests");
  await mkdir(parent, { recursive: true });
  const directory = await mkdtemp(resolve(parent, name + "-"));
  await writeFile(
    resolve(directory, "index.html"),
    '<div id="root"></div><script type="module" src="./main.tsx"></script>',
  );
  await writeFile(resolve(directory, "main.tsx"), source);
  const reservation = createServer();
  await new Promise<void>((done) => reservation.listen(0, "127.0.0.1", done));
  const { port } = reservation.address() as { port: number };
  await new Promise<void>((done) => reservation.close(() => done()));
  const origin = `http://127.0.0.1:${port}`;
  const child = spawn(
    process.execPath,
    [
      resolve(web, "node_modules/vite/bin/vite.js"),
      "--host",
      "127.0.0.1",
      "--port",
      String(port),
      "--strictPort",
    ],
    { cwd: web, stdio: ["ignore", "pipe", "pipe"] },
  );
  let startup = "";
  child.stdout?.on("data", (data) => {
    startup = (startup + String(data)).slice(-8000);
  });
  child.stderr?.on("data", (data) => {
    startup = (startup + String(data)).slice(-8000);
  });
  const close = async () => {
    if (child.exitCode === null) {
      child.kill("SIGTERM");
      await new Promise<void>((done) => child.once("exit", () => done()));
    }
    await rm(directory, { recursive: true, force: true });
  };
  try {
    await expect
      .poll(
        async () => {
          try {
            return (await fetch(origin + "/" + relative(web, directory) + "/index.html")).ok;
          } catch {
            return false;
          }
        },
        { timeout: 20000 },
      )
      .toBe(true);
  } catch (error) {
    await close();
    throw new Error("Component Vite server was not ready: " + startup, {
      cause: error,
    });
  }
  return {
    url: origin + "/" + relative(web, resolve(directory, "index.html")),
    close,
  };
}
