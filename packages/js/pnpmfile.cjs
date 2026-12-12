const { readFileSync, realpathSync } = require("node:fs");
const { join, sep } = require("node:path");

// pnpm 12.15 omits version on file: directory snapshots. Its peer checker then
// compares a literal path with the requested semver range. Keep pnpm's ranges
// and peer graph intact, supplying the version from the selected Core only.
const prefix = "../.runtime/core-source/packages/js/";
const root = realpathSync(__dirname);

exports.hooks = {
  afterAllResolved(lockfile) {
    for (const [id, entry] of Object.entries(lockfile.packages ?? {})) {
      const { type, directory } = entry.resolution ?? {};
      if (
        type !== "directory" ||
        !directory?.startsWith(prefix) ||
        !id.startsWith("@fpl/")
      )
        continue;
      const path = directory.slice(prefix.length);
      if (!/^(?:[a-z0-9-]+\/)?[a-z0-9-]+$/.test(path))
        throw new Error(`Invalid Core package path: ${path}`);
      const file = realpathSync(join(root, path, "package.json"));
      if (!file.startsWith(root + sep))
        throw new Error(`Package outside Core: ${path}`);
      const { name, version } = JSON.parse(readFileSync(file, "utf8"));
      if (
        id !== `${name}@file:${directory}` ||
        typeof version !== "string" ||
        !version
      ) {
        throw new Error(`Invalid Core package metadata: ${id}`);
      }
      entry.version = version;
    }
    return lockfile;
  },
};
