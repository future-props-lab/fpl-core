import {defineConfig} from 'vite';
import {resolve} from 'node:path';

const web = resolve(import.meta.dirname, '../../../../web/src');
export default defineConfig({
  publicDir: false,
  esbuild: {jsx: 'automatic'},
  resolve: {alias: {'@shared': resolve(web, 'shared'), '@platform': resolve(web, 'platform')}},
  plugins: [{
    name: 'shared-editor-session',
    enforce: 'pre',
    resolveId(id) {
      if (id === '../../shared/lifecycle') return {id: '@fpl/editor-session', external: true};
    },
  }],
  build: {
    lib: {entry: resolve(web, 'features/resources/ProductFilePicker.tsx'), formats: ['es'], fileName: () => 'index.js'},
    rollupOptions: {external: ['react', 'react/jsx-runtime', 'react-dom', '@tanstack/react-query']},
  },
});
