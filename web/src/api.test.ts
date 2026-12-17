import { expect, test } from "vitest";
import { createApi } from "./api";
import { strictFetch } from "./lib/strictFetch";
import type { AgentResponse } from "./types";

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
