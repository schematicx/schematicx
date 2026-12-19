// Builds the design app into refs/app.html: one self-contained file, with its JS, CSS and fonts inlined, so it opens
// from disk and can be attached to an issue as it is.
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import { viteSingleFile } from 'vite-plugin-singlefile';

// The page is app.html, so the preview's root sends you there.
const rootToPage = {
  name: 'root-to-page',
  configureServer(server) {
    server.middlewares.use((req, res, next) => {
      if (req.url !== '/') return next();
      res.writeHead(302, { Location: '/app.html' }).end();
    });
  },
};

export default defineConfig({
  plugins: [react(), viteSingleFile(), rootToPage],
  publicDir: false,
  server: { open: '/app.html' },
  build: {
    outDir: 'refs',
    emptyOutDir: true,
    sourcemap: false,
    // Every font must become a data URL.
    assetsInlineLimit: Number.MAX_SAFE_INTEGER,
    rollupOptions: { input: 'app.html' },
  },
});
