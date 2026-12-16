import { expect, test } from "vitest";
import { createApi } from "./api";
import { strictFetch } from "./lib/strictFetch";
import type { AgentResponse } from "./types";

const BUILD_1: AgentResponse = {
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
