import { defineConfig } from "vite";
import { resolve } from "node:path";

export default defineConfig({
  publicDir: false,
  esbuild: { jsx: "automatic" },
  build: {
    lib: {
      entry: resolve(import.meta.dirname, "src/index.tsx"),
      formats: ["es"],
      fileName: () => "index.js",
    },
    rollupOptions: {
      external: [
        "react",
        "react/jsx-runtime",
        "react-dom",
        "react-dom/client",
        "@fpl/editor-session",
      ],
    },
  },
});
