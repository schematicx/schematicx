import { expect, test } from "vitest";
import { createApi } from "./api";
import { strictFetch } from "./lib/strictFetch";
import type { AgentResponse, FactoryMapResponse } from "./types";

const BUILD_1: AgentResponse = {
  provider: "claude",
  startedAt: "2026-12-16T08:40:00Z",
  endedAt: "2026-12-16T08:45:00Z",
  elapsedSeconds: 300,
  entries: [
    { kind: "message", text: "Building." },
    { kind: "done", at: "2026-12-16T08:45:00Z", text: "built it", next: "review" },
  ],
};

test("Given the server knows agent build 1 of G-1 When getting it Then the answer is that agent's run", async () => {
  // Given
  const api = createApi(strictFetch({ "GET /api/work-items/G-1/agents/build/1": { status: 200, body: BUILD_1 } }));

  // When
  const result = await api.getAgent("G-1", "build", 1);

  // Then
  expect(result).toEqual({ kind: "ok", run: BUILD_1 });
});

test("Given the server does not know the agent When getting it Then the answer is not found", async () => {
  // Given
  const api = createApi(strictFetch({ "GET /api/work-items/G-1/agents/build/3": { status: 404 } }));

  // When
  const result = await api.getAgent("G-1", "build", 3);

  // Then
  expect(result).toEqual({ kind: "not-found" });
});

test("Given the server cannot be reached When getting an agent Then the answer is offline", async () => {
  // Given
  const api = createApi(strictFetch({ "GET /api/work-items/G-1/agents/build/1": "network down" }));

  // When
  const result = await api.getAgent("G-1", "build", 1);

  // Then
  expect(result).toEqual({ kind: "offline" });
});

test("Given a station name with a slash When getting its agent Then the station is sent as one path segment", async () => {
  // Given
  const api = createApi(strictFetch({ "GET /api/work-items/G-1/agents/a%2Fb/2": { status: 200, body: BUILD_1 } }));

  // When
  const result = await api.getAgent("G-1", "a/b", 2);

  // Then
  expect(result.kind).toBe("ok");
});

test("Given agent build 1 waits for a reply When replying Then the text is posted to its reply path and the answer is ok", async () => {
  // Given
  const posted: unknown[] = [];
  const api = createApi(
    strictFetch({
      "POST /api/work-items/G-1/agents/build/1/reply": (request) => {
        posted.push(request.body);
        return { status: 202 };
      },
    }),
  );

  // When
  const result = await api.replyToAgent("G-1", "build", 1, "Use the staging bucket.");

  // Then
  expect([result, posted]).toEqual([{ kind: "ok" }, [{ text: "Use the staging bucket." }]]);
});

test("Given an agent that is not waiting When replying Then the answer is not waiting", async () => {
  // Given
  const api = createApi(
    strictFetch({
      "POST /api/work-items/G-1/agents/build/1/reply": { status: 409, body: { error: "not waiting for a reply" } },
    }),
  );

  // When
  const result = await api.replyToAgent("G-1", "build", 1, "Hello");

  // Then
  expect(result).toEqual({ kind: "not-waiting" });
});

test("Given the server cannot be reached When replying Then the answer is offline", async () => {
  // Given
  const api = createApi(strictFetch({ "POST /api/work-items/G-1/agents/build/1/reply": "network down" }));

  // When
  const result = await api.replyToAgent("G-1", "build", 1, "Hello");

  // Then
  expect(result).toEqual({ kind: "offline" });
});

test("Given the server lists two factories When getting the factories Then the answer is that list", async () => {
  // Given
  const factories = [
    { key: "full", name: "Full", letter: "F", color: "oklch(0.66 0.08 160)", pendingEdits: [] },
    {
      key: "minimal",
      name: "Minimal",
      letter: "M",
      color: "oklch(0.68 0.12 230)",
      pendingEdits: [{ pullRequest: 18, url: "https://github.com/acme/factory-definition/pull/18" }],
    },
  ];
  const api = createApi(strictFetch({ "GET /api/factories": { status: 200, body: factories } }));

  // When
  const result = await api.getFactories();

  // Then
  expect(result).toEqual({ kind: "ok", factories });
});

test("Given a factory map with a needs-input work item When getting it Then the work item shows as waiting at its station", async () => {
  // Given
  const body: FactoryMapResponse = {
    key: "full",
    name: "Full",
    letter: "F",
    color: "oklch(0.66 0.08 160)",
    stations: [{ name: "build", title: "Build", kind: "agent", spawned: 1 }],
    edges: [{ from: "build", to: "end", kind: "next" }],
    workItems: [{ id: "w-1", issue: 4, title: "Fix it", repo: "acme/billing", factory: "full", station: "build", status: "needs-input", startedAt: "2026-12-03T14:20:00Z" }],
  };
  const api = createApi(strictFetch({ "GET /api/factories/full/map": { status: 200, body } }));

  // When
  const result = await api.getFactoryMap("full");

  // Then
  if (result.kind !== "ok") throw new Error(`answer was ${result.kind}`);
  expect(result.map.stations).toEqual(body.stations);
  expect(result.map.edges).toEqual(body.edges);
  expect(result.map.workItems.map((item) => [item.id, item.station, item.status])).toEqual([["w-1", "build", "waiting"]]);
});

test("Given a factory map with a work item held for a PR merge When getting it Then its wire keeps what it waits for", async () => {
  // Given
  const held = { id: "w-2", issue: 5, title: "Ship it", repo: "acme/billing", factory: "full", station: "merge_wait", status: "needs-input" as const, startedAt: "2026-12-03T14:20:00Z", waitingOn: "github" as const, waitingFor: "pr_merged" as const, waitingPr: 9 };
  const body: FactoryMapResponse = { key: "full", name: "Full", letter: "F", color: "oklch(0.66 0.08 160)", stations: [], edges: [], workItems: [held] };
  const api = createApi(strictFetch({ "GET /api/factories/full/map": { status: 200, body } }));

  // When
  const result = await api.getFactoryMap("full");

  // Then
  if (result.kind !== "ok") throw new Error(`answer was ${result.kind}`);
  expect(result.map.workItemWires).toEqual([held]);
});

test("Given the server does not know the factory When getting its map Then the answer is not found", async () => {
  // Given
  const api = createApi(strictFetch({ "GET /api/factories/nope/map": { status: 404 } }));

  // When
  const result = await api.getFactoryMap("nope");

  // Then
  expect(result).toEqual({ kind: "not-found" });
});

test("Given the server cannot be reached When getting the factories Then the answer is offline", async () => {
  // Given
  const api = createApi(strictFetch({ "GET /api/factories": "network down" }));

  // When
  const result = await api.getFactories();

  // Then
  expect(result).toEqual({ kind: "offline" });
});

const EDIT = { changes: [{ path: "factories/full/stations/triage.md", content: "---\nnext: build\n---\nTriage.\n" }], deletes: [] };
const EDITS = "POST /api/factories/full/edits";

test("Given a factory's station files When getting them Then the answer is the files and how a save reaches them", async () => {
  // Given
  const files = {
    stations: [{ name: "triage", path: "factories/full/stations/triage.md", frontMatter: { next: "build" }, prompt: "Triage.\n", raw: "---\nnext: build\n---\nTriage.\n" }],
    saveBy: "folder",
  };
  const api = createApi(strictFetch({ "GET /api/factories/full/stations": { status: 200, body: files } }));

  // When
  const result = await api.getStations("full");

  // Then
  expect(result).toEqual({ kind: "ok", files });
});

test("Given an edit When checking it Then it is posted as a dry run and the answer is the loader's problems", async () => {
  // Given
  const sent: unknown[] = [];
  const problem = { file: "factories/full/stations/triage.md", station: "triage", key: "next", message: "no station buld" };
  const api = createApi(
    strictFetch({
      [EDITS]: (request) => {
        sent.push(request.body);
        return { status: 200, body: { key: "full", problems: [problem] } };
      },
    }),
  );

  // When
  const result = await api.checkEdit("full", EDIT);

  // Then
  expect({ result, sent }).toEqual({ result: { kind: "ok", problems: [problem] }, sent: [{ ...EDIT, dryRun: true }] });
});

test.each([
  ["a folder save", { status: 200, body: { key: "full", problems: [] } }, { kind: "saved" }],
  [
    "an opened pull request",
    { status: 201, body: { key: "full", problems: [], pullRequest: 18, url: "https://github.com/acme/defs/pull/18" } },
    { kind: "opened", pullRequest: 18, url: "https://github.com/acme/defs/pull/18" },
  ],
  [
    "the loader's problems",
    { status: 422, body: { key: "full", problems: [{ file: "factories/full/stations/triage.md", message: "bad" }] } },
    { kind: "problems", problems: [{ file: "factories/full/stations/triage.md", message: "bad" }] },
  ],
  ["a refusal", { status: 409, body: { error: "the factory 'full' has an open edit pull request" } }, { kind: "refused", message: "the factory 'full' has an open edit pull request" }],
])("Given the server answers %s When saving an edit Then the answer says so", async (_name, answer, expected) => {
  // Given
  const sent: unknown[] = [];
  const api = createApi(
    strictFetch({
      [EDITS]: (request) => {
        sent.push(request.body);
        return answer;
      },
    }),
  );

  // When
  const result = await api.saveEdit("full", EDIT);

  // Then
  expect({ result, sent }).toEqual({ result: expected, sent: [{ ...EDIT, dryRun: false }] });
});
