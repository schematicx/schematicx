import { describe, expect, it } from "vitest";
import { parseRoute } from "../router";
import type { FactoryLayout } from "../types";
import { fakeApi, sameServer } from "./fakeApi";
import { WORK_ITEMS } from "./sample";
import { issueWorkItems } from "../lib/issueItems";
import { floorPullRequestRows } from "../lib/pullRequests";
import { OLD_FACTORIES, oldScenes, oldWorkItems, type OldScene } from "./oldWorld";

const MOVED: FactoryLayout = { pos: { review: [40, 220] }, lines: {} };

describe("fakeApi factory layout", () => {
  it("Given a layout PUT for Full When the layout is read again Then it answers what was stored", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=full"));
    await api.saveFactoryLayout("full", MOVED);

    // When
    const layout = await api.getFactoryLayout("full");

    // Then
    expect(layout).toEqual(MOVED);
  });

  it("Given Full's moved sample layout is deleted When the layout is read again Then nothing is stored", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=full/edit/layout=moved"));
    await api.resetFactoryLayout("full");

    // When
    const layout = await api.getFactoryLayout("full");

    // Then
    expect(layout).toEqual({ pos: {}, lines: {} });
  });

  it("Given Full's shaped sample When its Merge to Build line is deleted Then later reads hold no shape for that line", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=full/edit/layout=shaped"));

    // When
    const ok = await api.deleteLayoutLine("full", "merge>build");

    // Then
    expect(ok).toBe(true);
    expect((await api.getFactoryLayout("full"))?.lines).not.toHaveProperty(["merge>build"]);
  });
});

const listed = async (hash: string) => {
  const api = fakeApi(parseRoute(hash));
  const [list, factories] = await Promise.all([api.getWorkItems(), api.getFactories()]);
  if (list.kind !== "ok" || factories.kind !== "ok") throw new Error(`${hash} answered offline`);
  return { items: list.list.wire.map((item) => `${item.factory} #${item.issue}`), floors: factories.factories.map((f) => f.key) };
};

describe("fakeApi work items by page", () => {
  it("Given the fixtures page on #issues When its work items and factories are read Then they are the old world's 13 on bugs, core and minimal", async () => {
    // Given
    const hash = "#issues";

    // When
    const { items, floors } = await listed(hash);

    // Then
    expect(floors).toEqual(["bugs", "core", "minimal"]);
    expect(items.toSorted()).toEqual(
      [
        "bugs #51", "bugs #55", "bugs #57",
        "core #39", "core #42", "core #118", "core #121", "core #127", "core #135", "core #140",
        "minimal #9", "minimal #12", "minimal #14",
      ].toSorted(),
    );
  });

  it("Given the fixtures page on #inbox When its work items and factories are read Then they are the old world's", async () => {
    // Given
    const hash = "#inbox";

    // When
    const { items, floors } = await listed(hash);

    // Then
    expect(floors).toEqual(OLD_FACTORIES.map((factory) => factory.key));
    expect(items).toEqual(oldWorkItems([]).map((item) => `${item.factory} #${item.issue}`));
  });

  it("Given the fixtures page on #overview When its work items and factories are read Then they are Go's sample", async () => {
    // Given
    const hash = "#overview";

    // When
    const { items, floors } = await listed(hash);

    // Then
    expect(floors).toEqual(["full", "minimal"]);
    expect(items).toEqual(WORK_ITEMS.map((item) => `${item.factory} #${item.issue}`));
  });

  it("Given the fixtures page on #work-items/empty When its work items and factories are read Then the list is empty on Go's factories", async () => {
    // Given
    const hash = "#work-items/empty";

    // When
    const { items, floors } = await listed(hash);

    // Then
    expect(floors).toEqual(["full", "minimal"]);
    expect(items).toEqual([]);
  });
});

describe("sameServer", () => {
  it.each([
    ["#issues", "#issues/state=run/q=seat/sort-menu", true],
    ["#issues", "#issues/empty", false],
    ["#issues/state=run", "#issues/github-error", false],
    ["#work-items", "#issues", false],
    ["#prs", "#prs/state=all/sort=biggest/sort-menu", true],
    ["#prs", "#issues", false],
    ["#overview", "#overview/factory=full", false],
  ])("Given %s When the hash becomes %s Then keeping the server is %s", (from, to, kept) => {
    // Given
    const before = parseRoute(from);

    // When
    const same = sameServer(before, parseRoute(to));

    // Then
    expect(same).toBe(kept);
  });
});

const agentOf118 = async (scenes: readonly OldScene[]) => {
  const list = await fakeApi(parseRoute("#issues"), scenes).getWorkItems();
  if (list.kind !== "ok") throw new Error("#issues answered offline");
  return list.list.wire.find((item) => item.factory === "core" && item.issue === 118)?.agentNumber;
};

describe("fakeApi old world scenes", () => {
  it("Given the agents scene When #issues reads its work items Then #118 runs its second agent", async () => {
    // Given
    const scenes: OldScene[] = ["agents"];

    // When
    const agent = await agentOf118(scenes);

    // Then
    expect(agent).toBe(2);
  });

  it("Given no scene When #issues reads its work items Then #118 runs its first agent", async () => {
    // Given
    const scenes: OldScene[] = [];

    // When
    const agent = await agentOf118(scenes);

    // Then
    expect(agent).toBe(1);
  });
});

const prsOn = async (hash: string, scenes: readonly OldScene[]) => {
  const api = fakeApi(parseRoute(hash), scenes);
  const [list, factories] = await Promise.all([api.getWorkItems(), api.getFactories()]);
  if (list.kind !== "ok" || factories.kind !== "ok") throw new Error(`${hash} answered offline`);
  return floorPullRequestRows(issueWorkItems(list.list.wire, factories.factories)).map((row) => ({ ...row.pr, floor: row.floor }));
};

describe("fakeApi on #prs", () => {
  it("Given the prs-only scene When #prs reads its work items Then core's PRs are the design's four with its diffs", async () => {
    // Given
    const scenes: OldScene[] = ["prs-only"];

    // When
    const prs = await prsOn("#prs", scenes);

    // Then
    expect(prs.filter((pr) => pr.floor === "core").map((pr) => pr.number).toSorted((a, b) => a - b)).toEqual([18, 22, 130, 141]);
    expect(prs.find((pr) => pr.number === 141)).toMatchObject({ additions: 214, deletions: 38 });
  });

  it("Given no scene When #prs reads its work items Then the old world's other PRs are listed too", async () => {
    // Given
    const scenes: OldScene[] = [];

    // When
    const prs = await prsOn("#prs", scenes);

    // Then
    expect(prs.map((pr) => pr.number)).toEqual(expect.arrayContaining([58, 129, 123, 141, 18, 130, 22]));
  });
});

describe("oldScenes", () => {
  it.each([
    ["?scene=agents", ["agents"]],
    ["?scene=spawns,agents", ["agents"]],
    ["?scene=prs-only", ["prs-only"]],
    ["?scene=nosuch", []],
    ["", []],
  ])("Given the search %s When it is read Then the old world's scenes are %j", (search, expected) => {
    // Given
    const query = search;

    // When
    const scenes = oldScenes(query);

    // Then
    expect(scenes).toEqual(expected);
  });
});
