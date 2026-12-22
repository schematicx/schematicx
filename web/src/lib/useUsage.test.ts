import { act, renderHook, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { createApi, type Fetcher } from "../api";
import type { MergedPullRequestWire, UsageFactoryWire } from "../types";
import { useUsage, type MergedPullRequest } from "./usage";

const pr: MergedPullRequest = {
  repo: "o/r",
  number: 7,
  ref: "F-7",
  title: "Add x",
  floor: "feature",
  mergedAt: 0,
  changedLines: 120,
  tokens: { build: 90_000 },
};

const second: MergedPullRequest = { ...pr, number: 8, ref: "F-8", title: "Add y", mergedAt: 1 };

const feature: UsageFactoryWire = { key: "feature", name: "feature", letter: "F", stations: ["build", "merge"] };

const wire = ({ floor, mergedAt, ...rest }: MergedPullRequest): MergedPullRequestWire => ({ ...rest, factory: floor, mergedAt: new Date(mergedAt).toISOString() });

const usageBody = (prs: MergedPullRequest[]) => ({ factories: [feature], pullRequests: prs.map(wire) });

const answer = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });

const answering = (...answers: Response[]) => {
  let call = 0;
  return createApi(() => Promise.resolve(answers[call++]!));
};

// A response whose body arrives when the test delivers it.
class LateResponse extends Response {
  constructor(private readonly later: Promise<unknown>) {
    super(null, { status: 200 });
  }

  override json(): Promise<unknown> {
    return this.later;
  }
}

// A macrotask runs only after every pending promise callback, so the hook has handled the answer by then.
const settle = () => act(() => new Promise<void>((resolve) => setTimeout(resolve, 0)));

describe("useUsage", () => {
  it("Given a fetch that must be called unbound like the browser's When the page opens Then it loads the merged PRs", async () => {
    // Given
    const fetcher: Fetcher = function (this: unknown) {
      if (this !== undefined) throw new TypeError("Illegal invocation");
      return Promise.resolve(new Response(JSON.stringify(usageBody([pr]))));
    };
    const api = createApi(fetcher);

    // When
    const { result } = renderHook(() => useUsage(true, api));

    // Then
    await waitFor(() => expect(result.current.pullRequests).toEqual([pr]));
  });

  it("Given two PRs loaded When the page opens again and the server refuses Then the two PRs are kept", async () => {
    // Given
    const api = answering(answer(200, usageBody([pr, second])), answer(503, usageBody([pr])));
    const { result, rerender } = renderHook(({ active }) => useUsage(active, api), { initialProps: { active: true } });
    await waitFor(() => expect(result.current.pullRequests).toEqual([pr, second]));
    rerender({ active: false });

    // When
    rerender({ active: true });
    await settle();

    // Then
    expect(result.current.pullRequests).toEqual([pr, second]);
  });

  it("Given two PRs loaded When the page opens again and the answer is not a list Then the two PRs are kept", async () => {
    // Given
    const api = answering(answer(200, usageBody([pr, second])), answer(200, {}));
    const { result, rerender } = renderHook(({ active }) => useUsage(active, api), { initialProps: { active: true } });
    await waitFor(() => expect(result.current.pullRequests).toEqual([pr, second]));
    rerender({ active: false });

    // When
    rerender({ active: true });
    await settle();

    // Then
    expect(result.current.pullRequests).toEqual([pr, second]);
  });

  it("Given a load whose body is not read yet When the page closes before it arrives Then the PRs stay empty", async () => {
    // Given
    let deliver: (body: unknown) => void = () => undefined;
    const body = new Promise<unknown>((resolve) => {
      deliver = resolve;
    });
    const api = createApi(() => Promise.resolve(new LateResponse(body)));
    const { result, rerender } = renderHook(({ active }) => useUsage(active, api), { initialProps: { active: true } });

    // When
    rerender({ active: false });
    deliver(usageBody([pr, second]));
    await settle();

    // Then
    expect(result.current.pullRequests).toEqual([]);
  });
});
