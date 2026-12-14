// Builds the design into refs/app.html: one self-contained file, with its JS, CSS, fonts and images inlined,
// so a ref opens from disk and can be attached to an issue as it is.
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import { viteSingleFile } from 'vite-plugin-singlefile';

export default defineConfig({
  plugins: [react(), viteSingleFile()],
  build: { outDir: 'refs', emptyOutDir: true, rollupOptions: { input: 'app.html' } },
});
