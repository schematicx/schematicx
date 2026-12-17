import { act, renderHook, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { createApi } from "../api";
import type { MergedPullRequestWire, UsageFactoryWire } from "../types";
import { strictFetch, type Answer } from "./strictFetch";
import { useUsage, type MergedPullRequest } from "./usage";

const wirePr: MergedPullRequestWire = {
  repo: "o/r",
  number: 7,
  ref: "F-7",
  title: "Add x",
  factory: "feature",
  mergedAt: "2026-11-23T10:00:00Z",
  changedLines: 120,
  tokens: { build: 90_000 },
};

const secondWire: MergedPullRequestWire = { ...wirePr, number: 8, ref: "F-8", title: "Add y", mergedAt: "2026-11-23T11:30:00Z" };

const pr: MergedPullRequest = { ...wirePr, mergedAt: Date.UTC(2026, 10, 23, 10) };
const second: MergedPullRequest = { ...secondWire, mergedAt: Date.UTC(2026, 10, 23, 11, 30) };

const feature: UsageFactoryWire = { key: "feature", name: "feature", letter: "F", stations: ["build", "merge"] };

const usageBody = (pullRequests: unknown) => ({ factories: [feature], pullRequests });

const answering = (...answers: Answer[]) => {
  let call = 0;
  return createApi(strictFetch({ "GET /api/usage": () => answers[call++]! }));
};

// A macrotask runs only after every pending promise callback, so the hook has handled the answer by then.
const settle = () => act(() => new Promise<void>((resolve) => setTimeout(resolve, 0)));

describe("useUsage", () => {
  it("Given a server with one factory and one merged PR When the page opens Then it loads them with mergedAt in epoch milliseconds", async () => {
    // Given
    const api = answering({ status: 200, body: usageBody([wirePr]) });

    // When
    const { result } = renderHook(() => useUsage(true, api));

    // Then
    await waitFor(() => expect(result.current).toEqual({ factories: [feature], pullRequests: [pr] }));
  });

  it.each([
    ["the server refuses with 401", { status: 401 }],
    ["the server fails with 500", { status: 500, body: { error: "boom" } }],
    ["pullRequests is not a list", { status: 200, body: usageBody({}) }],
    ["a factory is null", { status: 200, body: { factories: [null], pullRequests: [] } }],
    ["a factory's station is not a name", { status: 200, body: { factories: [{ ...feature, stations: [1] }], pullRequests: [] } }],
    ["a PR's ref is a number", { status: 200, body: usageBody([{ ...wirePr, ref: 7 }]) }],
    ["a PR's tokens are a list", { status: 200, body: usageBody([{ ...wirePr, tokens: [] }]) }],
    ["a PR's tokens hold a text", { status: 200, body: usageBody([{ ...wirePr, tokens: { build: "many" } }]) }],
  ] satisfies [string, Answer][])("Given two PRs loaded When the page opens again and %s Then the two PRs are kept", async (_case, refusal) => {
    // Given
    const api = answering({ status: 200, body: usageBody([wirePr, secondWire]) }, refusal);
    const { result, rerender } = renderHook(({ active }) => useUsage(active, api), { initialProps: { active: true } });
    await waitFor(() => expect(result.current.pullRequests).toEqual([pr, second]));
    rerender({ active: false });

    // When
    rerender({ active: true });
    await settle();

    // Then
    expect(result.current.pullRequests).toEqual([pr, second]);
  });

  it("Given a load whose answer has not arrived When the page closes before it arrives Then the usage stays empty", async () => {
    // Given
    let deliver: (answer: Answer) => void = () => undefined;
    const pending = new Promise<Answer>((resolve) => {
      deliver = resolve;
    });
    const api = createApi(strictFetch({ "GET /api/usage": () => pending }));
    const { result, rerender } = renderHook(({ active }) => useUsage(active, api), { initialProps: { active: true } });

    // When
    rerender({ active: false });
    deliver({ status: 200, body: usageBody([wirePr, secondWire]) });
    await settle();

    // Then
    expect(result.current).toEqual({ factories: [], pullRequests: [] });
  });
});
