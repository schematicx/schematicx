// Serves made-up releases for scripts/install_test.sh on 127.0.0.1 and prints the port it got.
// Usage: node install_test_server.mjs <root>
// <root>/download/<tag>/<file> is served as is; /latest redirects to /tag/<the tag in <root>/latest>, read on each
// request so that a test can move the latest release.
import { createReadStream, readFileSync, statSync } from "node:fs";
import { createServer } from "node:http";
import { join, normalize, sep } from "node:path";

const root = normalize(process.argv[2]);

const server = createServer((req, res) => {
  let path;
  try {
    path = decodeURIComponent(new URL(req.url, "http://127.0.0.1").pathname);
  } catch {
    res.writeHead(400).end();
    return;
  }
  if (path === "/latest") {
    let tag;
    try {
      tag = readFileSync(join(root, "latest"), "utf8").trim();
    } catch {
      res.writeHead(404).end();
      return;
    }
    res.writeHead(302, { Location: `/tag/${tag}` }).end();
    return;
  }
  if (path.startsWith("/tag/")) {
    res.writeHead(200, { "Content-Type": "text/plain" }).end("release page\n");
    return;
  }
  const file = normalize(join(root, path));
  if (!path.startsWith("/download/") || !file.startsWith(root + sep)) {
    res.writeHead(404).end();
    return;
  }
  let size;
  try {
    const stat = statSync(file);
    if (!stat.isFile()) throw new Error("not a file");
    size = stat.size;
  } catch {
    res.writeHead(404).end();
    return;
  }
  res.writeHead(200, { "Content-Length": size, "Content-Type": "application/octet-stream" });
  if (req.method === "HEAD") {
    res.end();
    return;
  }
  createReadStream(file).pipe(res);
});

server.listen(0, "127.0.0.1", () => {
  process.stdout.write(`${server.address().port}\n`);
});
