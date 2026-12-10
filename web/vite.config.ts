import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react-swc'
import tailwindcss from '@tailwindcss/vite'
import { fileURLToPath, URL } from 'node:url'

// The bundle lands inside the Go package so `go build` embeds it unchanged
// (internal/web/static). Base is absolute because the console is served under
// /p/<project>/ while its assets live at /static/.
//
// The component library lives in this repository (web/packages/{ui,theme}) and
// is consumed as source: no package build, just tsconfig paths + these aliases.
//
// Build toolchain note: esbuild is switched off on purpose (SWC for TS/JSX,
// terser for minification, lightningcss for CSS). esbuild shells out to a native
// binary that writes its input to a temp file and deletes it; on locked-down
// Windows hosts that delete is denied and the build dies on its own scratch
// file. SWC and lightningcss are in-process addons, so nothing to delete.
//
// The dev dependency optimizer is the one build step that still calls esbuild
// (for pre-bundling, not for transforms). The browser dev server needs it, but
// the test suites do not: tests/helpers/vite.ts turns it off so `pnpm test` does
// not depend on esbuild being able to write files.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  esbuild: false,
  // Production serves project pages at /p/<id>/ with assets under /static/.
  // In dev the page itself lives at /, so set ZRCIN_DEV_BASE=/ to keep the
  // console's own routes (/p/<id>/, /g/) working under the Vite server.
  base: process.env.ZRCIN_DEV_BASE || '/static/',
  resolve: {
    alias: [
      {
        find: '@cyber/ui',
        replacement: fileURLToPath(new URL('./packages/ui/src', import.meta.url)),
      },
      {
        find: '@cyber/theme',
        replacement: fileURLToPath(new URL('./packages/theme/src', import.meta.url)),
      },
      { find: '@', replacement: fileURLToPath(new URL('./src', import.meta.url)) },
    ],
    dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
  },
  build: {
    outDir: '../internal/web/static',
    emptyOutDir: true,
    assetsDir: 'assets',
    sourcemap: false,
    // A local Go process serves this page, never an old browser.
    target: 'esnext',
    minify: 'terser',
    cssMinify: 'lightningcss',
    terserOptions: {
      compress: { drop_console: false, drop_debugger: true },
    },
    chunkSizeWarningLimit: 900,
  },
  server: {
    host: '127.0.0.1',
    port: 5173,
    // `go run ./cmd/zrcin` listens on 8080 by default; set ZRCIN_API when the
    // local instance runs elsewhere (ZRCIN_API=http://127.0.0.1:8090 pnpm dev).
    proxy: {
      '/api': process.env.ZRCIN_API || 'http://127.0.0.1:8080',
      '^/p/[^/]+/api': process.env.ZRCIN_API || 'http://127.0.0.1:8080',
      // The login page and its form POST are served by the Go process; proxying
      // them keeps the dev origin's cookie usable for both /p/ and /api/.
      '/login': process.env.ZRCIN_API || 'http://127.0.0.1:8080',
      '/logout': process.env.ZRCIN_API || 'http://127.0.0.1:8080',
    },
  },
})
