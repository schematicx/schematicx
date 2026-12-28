import { execFileSync } from "node:child_process";
import { writeFileSync } from "node:fs";
import path from "node:path";
import { DatabaseSync } from "node:sqlite";

// What the seed holds, for the tests to expect. Every work item is one the engine never picks up: ended, failed
// waiting for Retry, or waiting for a person; anything else would start an agent.
export const seeded = {
  repo: "acme/widgets",
  mergedWorkItem: {
    ref: "M-1",
    title: "Add x",
    pr: 7,
    lines: 25,
    inputTokens: 8000,
    outputTokens: 200,
    message: "I added x.txt with 25 lines.",
    summary: "Added x in PR #7.",
  },
  factory: { key: "minimal", name: "Minimal", station: "answer", stationTitle: "Answer" },
  failedWorkItem: { ref: "M-2", title: "Fix y", issue: 4, failure: "claude exited 1" },
};

function git(dir, args, env = {}) {
  execFileSync("git", ["-C", dir, "-c", "user.name=test", "-c", "user.email=test", ...args], {
    env: { ...process.env, ...env },
    stdio: "pipe",
  });
}

// Makes clone a clone of a bare origin with main, whose origin's main also has the squash commit "Add x (#7)" adding
// 25 lines an hour ago, which the clone has not fetched; the start sweep measures that PR from it.
export function seedRepo(clone, origin) {
  const { pr, title, lines } = seeded.mergedWorkItem;
  execFileSync("git", ["-C", origin, "init", "--quiet", "--bare", "--initial-branch=main"]);
  execFileSync("git", ["-C", clone, "init", "--quiet", "--initial-branch=main"]);
  git(clone, ["commit", "--quiet", "--allow-empty", "-m", "init"]);
  git(clone, ["remote", "add", "origin", origin]);
  git(clone, ["push", "--quiet", "origin", "main"]);
  git(clone, ["remote", "set-head", "origin", "main"]);
  const text = Array.from({ length: lines }, (_, i) => `line ${i + 1}`).join("\n");
  writeFileSync(path.join(clone, "x.txt"), `${text}\n`);
  git(clone, ["add", "x.txt"]);
  const date = new Date(Date.now() - 3_600_000).toISOString();
  git(clone, ["commit", "--quiet", "-m", `${title} (#${pr})`], { GIT_AUTHOR_DATE: date, GIT_COMMITTER_DATE: date });
  git(clone, ["push", "--quiet", "origin", "main"]);
  git(clone, ["reset", "--quiet", "--hard", "HEAD^"]);
}

// Fills the database of an initialised home, before `schematicx start`: M-1 ended done with PR #7, titled like it,
// after one run at answer that spent 8000 input and 200 output tokens, whose chat holds one agent message and the final summary, and M-2 still at answer, its one run failed and waiting for Retry.
export function seedDatabase(dbPath) {
  const { pr, title, inputTokens, outputTokens, message, summary } = seeded.mergedWorkItem;
  const db = new DatabaseSync(dbPath);
  try {
    const now = new Date().toISOString().replace(/\.\d+Z$/, "Z");
    const ticket = db
      .prepare(
        `INSERT INTO tickets (tracker, key, tracker_id, url, title, text, author, created_at, state)
         VALUES ('github', 'acme/widgets#3', '', 'https://github.com/acme/widgets/issues/3', ?, '', 'octo', ?, 'done')`,
      )
      .run(title, now);
    const workItem = db
      .prepare(
        `INSERT INTO work_items (factory, letter, number, repo, ticket_id, title, body, station, created_at, ended,
           pr_number, pr_url, pr_title)
         VALUES ('minimal', 'M', 1, ?, ?, ?, '', 'answer', ?, 1, ?, ?, ?)`,
      )
      .run(seeded.repo, ticket.lastInsertRowid, title, now, pr, `https://github.com/${seeded.repo}/pull/${pr}`, title);
    const run = db
      .prepare(
        `INSERT INTO runs (work_item_id, status, started_at, ended_at, station, input_tokens, output_tokens,
           finish_summary, finish_short, finish_next)
         VALUES (?, 'done', ?, ?, 'answer', ?, ?, ?, 'added x', 'end')`,
      )
      .run(workItem.lastInsertRowid, now, now, inputTokens, outputTokens, summary);
    const entry = db.prepare("INSERT INTO run_entries (run_id, seq, kind, data, created_at) VALUES (?, ?, ?, ?, ?)");
    entry.run(run.lastInsertRowid, 1, "message", JSON.stringify({ text: message }), now);
    entry.run(run.lastInsertRowid, 2, "done", JSON.stringify({ at: now, text: summary, next: "end" }), now);
    db.prepare("UPDATE work_items SET seq = 2 WHERE id = ?").run(workItem.lastInsertRowid);
    seedFailedWorkItem(db, now);
    db.prepare("INSERT INTO letter_counters (letter, last_number) VALUES ('M', 2)").run();
  } finally {
    db.close();
  }
}

function seedFailedWorkItem(db, now) {
  const { title, issue, failure } = seeded.failedWorkItem;
  const ticket = db
    .prepare(
      `INSERT INTO tickets (tracker, key, tracker_id, url, title, text, author, created_at, state)
       VALUES ('github', ?, '', ?, ?, '', 'octo', ?, 'in_progress')`,
    )
    .run(`${seeded.repo}#${issue}`, `https://github.com/${seeded.repo}/issues/${issue}`, title, now);
  const workItem = db
    .prepare(
      `INSERT INTO work_items (factory, letter, number, repo, ticket_id, title, body, station, created_at, ended)
       VALUES ('minimal', 'M', 2, ?, ?, ?, '', 'answer', ?, 0)`,
    )
    .run(seeded.repo, ticket.lastInsertRowid, title, now);
  db.prepare(
    `INSERT INTO runs (work_item_id, status, failure_reason, started_at, ended_at, station)
     VALUES (?, 'failed', ?, ?, ?, 'answer')`,
  ).run(workItem.lastInsertRowid, failure, now, now);
}
