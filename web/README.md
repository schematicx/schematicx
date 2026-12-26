# web

The React client, built into `web/dist` and embedded in the binary.

`public/icon-32.png`, the tab icon for browsers that show no SVG icon, is rendered from `public/icon.svg`: after a
change to the SVG, run `node render-icon.mjs` in `pixel-diff/` and commit the new PNG.
