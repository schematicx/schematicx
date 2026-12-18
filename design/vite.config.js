// Builds the design into refs/app.html: one self-contained file, with its JS, CSS, fonts and images inlined,
// so a ref opens from disk and can be attached to an issue as it is.
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import { viteSingleFile } from 'vite-plugin-singlefile';

// The page is app.html, so the preview's root sends you there.
const rootToApp = {
  name: 'root-to-app',
  configureServer(server) {
    server.middlewares.use((req, res, next) => {
      if (req.url !== '/') return next();
      res.writeHead(302, { Location: '/app.html' }).end();
    });
  },
};

export default defineConfig({
  plugins: [react(), viteSingleFile(), rootToApp],
  server: { open: '/app.html' },
  // refs/ also holds old-client.html, built by tools/build-old-client.mjs, so the build must not empty it.
  build: { outDir: 'refs', emptyOutDir: false, rollupOptions: { input: 'app.html' } },
});
