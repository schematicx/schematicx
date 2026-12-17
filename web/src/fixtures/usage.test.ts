import { afterEach, describe, expect, it, vi } from "vitest";
import { sampleUsage as designSampleUsage } from "../../../design/src/data/usage";
import { parseRoute } from "../router";
import { fakeApi } from "./fakeApi";
import { sampleUsage } from "./usage";

// Mon 23 Nov 2026, 14:40 in the browser's local time.
const NOW = new Date(2026, 10, 23, 14, 40).getTime();

const identity = (prs: { ref: string | null; title: string; mergedAt: number }[]) => prs.map(({ ref, title, mergedAt }) => ({ ref, title, mergedAt }));

afterEach(() => {
  vi.useRealTimers();
});

describe("the usage fixture", () => {
  it("Given the design's and the client's sample When both are drawn on the same day Then they hold the same PRs by ref, title and date", () => {
    // Given
    const repo = "acme/layout-studio";

    // When
    const client = sampleUsage(NOW, repo);
    const design = designSampleUsage(NOW, repo);

    // Then
    expect(identity(client)).toEqual(identity(design));
  });

  it("Given the fake API When asking for /api/usage Then it answers the three factories and the sample's PRs with mergedAt as RFC 3339 times", async () => {
    // Given
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(NOW);
    const api = fakeApi(parseRoute("#metrics"));

    // When
    const result = await api.getUsage();

    // Then
    if (result.kind !== "ok") throw new Error(`usage answer: ${result.kind}`);
    expect(result.usage.factories.map((f) => [f.key, f.letter, f.stations.length])).toEqual([["bugs", "B", 4], ["core", "C", 8], ["minimal", "M", 4]]);
    expect(identity(result.usage.pullRequests)).toEqual(identity(sampleUsage(NOW, "acme/layout-studio")));
  });
});
