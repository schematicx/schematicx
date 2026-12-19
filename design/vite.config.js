// Builds the old client's fixtures page into refs/old-client.html: one self-contained file, with its JS, CSS and
// fonts inlined, so it opens from disk and can be attached to an issue as it is.
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import { viteSingleFile } from 'vite-plugin-singlefile';

// The page is old-client.html, so the preview's root sends you there.
const rootToPage = {
  name: 'root-to-page',
  configureServer(server) {
    server.middlewares.use((req, res, next) => {
      if (req.url !== '/') return next();
      res.writeHead(302, { Location: '/old-client.html' }).end();
    });
  },
};

export default defineConfig({
  plugins: [react(), viteSingleFile(), rootToPage],
  publicDir: false,
  server: { open: '/old-client.html' },
  build: {
    outDir: 'refs',
    // refs/ also holds app.html, which this build does not write.
    emptyOutDir: false,
    sourcemap: false,
    // Every font must become a data URL.
    assetsInlineLimit: Number.MAX_SAFE_INTEGER,
    rollupOptions: { input: 'old-client.html' },
  },
});
