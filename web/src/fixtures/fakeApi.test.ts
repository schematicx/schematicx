import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { parseRoute } from "../router";
import type { FactoryLayout, WorkItemWire } from "../types";
import { fakeApi, goSampleApi, overviewWorldOf, sameServer } from "./fakeApi";
import { WORK_ITEMS } from "./sample";
import { issueWorkItems } from "../lib/issueItems";
import { floorPullRequestRows } from "../lib/pullRequests";
import { addStation } from "../lib/draftMap";
import { editBody } from "../lib/dryRun";
import { OLD_FACTORIES, oldScenes, oldWorkItems, type OldScene } from "./oldWorld";

const MOVED: FactoryLayout = { pos: { review: [40, 220] }, lines: {} };

describe("fakeApi factory layout", () => {
  it("Given Review's position PUT for Full When the layout is read again Then it answers what was stored", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=full"));
    await api.saveStationPosition("full", "review", 40, 220);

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
    expect(layout).toBeNull();
  });

  it("Given Full's shaped sample When its Merge to Build line is deleted Then later reads hold no shape for that line", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=full/edit/layout=shaped"));

    // When
    const ok = await api.deleteLayoutLine("full", "merge>build");

    // Then
    expect(ok).toBe(true);
    expect((await api.getFactoryLayout("full"))?.lines ?? {}).not.toHaveProperty(["merge>build"]);
  });
});

// A work item from a Jira or Linear ticket has no issue number, only its ticket key.
const itemLabel = (item: Pick<WorkItemWire, "factory" | "issue"> & { ticket?: WorkItemWire["ticket"] }) => `${item.factory} ${item.ticket?.key ?? `#${item.issue}`}`;

const listed = async (hash: string) => {
  const api = fakeApi(parseRoute(hash));
  const [list, factories] = await Promise.all([api.getWorkItems(), api.getFactories()]);
  if (list.kind !== "ok" || factories.kind !== "ok") throw new Error(`${hash} answered offline`);
  return { items: list.list.wire.map(itemLabel), floors: factories.factories.map((f) => f.key) };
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
        "core LS-412", "core #42", "core #118", "core #121", "core #127", "core ENG-212", "core #140",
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
    expect(items).toEqual(oldWorkItems([]).map(itemLabel));
  });

  it("Given the fixtures page on #overview When its work items and factories are read Then they are Go's sample", async () => {
    // Given
    const hash = "#overview";

    // When
    const { items, floors } = await listed(hash);

    // Then
    expect(floors).toEqual(["full", "minimal"]);
    expect(items).toEqual(WORK_ITEMS.map(itemLabel));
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
    ["#issues", "#issues/unreadable-repo", false],
    ["#work-items", "#issues", false],
    ["#prs", "#prs/state=all/sort=biggest/sort-menu", true],
    ["#prs", "#issues", false],
    ["#overview", "#overview/factory=full", false],
    ["#overview/factory=full/saved/station=triage", "#overview/factory=full/edit/station=triage", true],
    ["#overview/factory=full/edit/draft=problems", "#overview/factory=full/edit/station=build", true],
    ["#overview/factory=full", "#overview/factory=minimal", false],
    ["#activity", "#activity/floor=bugs/event=fail,need/period=30d/q=inv", true],
    ["#activity", "#work-item/C-118", false],
    ["#activity/floor=bugs", "#work-item/C-118/back=activity", true],
    ["#work-item/C-118/back=activity", "#activity/floor=bugs", true],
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

  it("Given the agents scene When #118's agent page asks for both Review agents Then each answers its own handoff", async () => {
    // Given
    const api = fakeApi(parseRoute("#work-item/118/agent/review/2"), ["agents"]);

    // When
    const answers = await Promise.all([api.getAgent("C-118", "review", 1), api.getAgent("C-118", "review", 2)]);

    // Then
    const handoffs = answers.map((answer) => (answer.kind === "ok" ? answer.run.entries.find((e) => e.kind === "handoff") : undefined));
    expect(handoffs.map((h) => h?.kind === "handoff" && h.from)).toEqual(["build", "fix"]);
  });

  it("Given the agents scene When #118's page is read Then Review ran twice, a Fix between, the second still running", async () => {
    // Given
    const api = fakeApi(parseRoute("#work-item/118/agent/review/2"), ["agents"]);

    // When
    const answer = await api.getWorkItem("118");

    // Then
    const agents = answer.kind === "ok" ? answer.wire.agents.slice(-3).map((a) => `${a.station}/${a.number}:${a.status}`) : [];
    expect(agents).toEqual(["review/1:done", "fix/1:done", "review/2:running"]);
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

describe("fakeApi spawns-back scene", () => {
  it("Given the spawns-back scene When #issues reads its work items Then minimal's #12 has one Review spawn out", async () => {
    // Given
    const scenes: OldScene[] = ["spawns-back"];

    // When
    const list = await fakeApi(parseRoute("#issues"), scenes).getWorkItems();

    // Then
    if (list.kind !== "ok") throw new Error("#issues answered offline");
    expect(list.list.wire.find((item) => item.id === "M-12")?.spawnStations).toEqual(["review"]);
  });

  it("Given the spawns-back scene When #12's page reads it Then Build waits on one of its three Review spawns, two back", async () => {
    // Given
    const scenes: OldScene[] = ["spawns-back"];

    // When
    const answer = await fakeApi(parseRoute("#work-item/M-12/back=issues"), scenes).getWorkItem("M-12");

    // Then
    if (answer.kind !== "ok") throw new Error(`#12 answered ${answer.kind}`);
    const spawns = answer.wire.agents.filter((agent) => agent.parent !== undefined);
    expect(spawns.map((agent) => [agent.station, agent.number, agent.status, agent.parent, agent.title])).toEqual([
      ["review", 1, "done", { station: "build", number: 1 }, "Drop debug lines from the uploader"],
      ["review", 2, "failed", { station: "build", number: 1 }, "Quiet the retry logger"],
      ["review", 3, "running", { station: "build", number: 1 }, "Trim the request log"],
    ]);
    expect(answer.wire.waitingOnSpawns).toBe(1);
    expect(answer.wire.run.startedAt).toBe("2026-11-02T10:08:00.000Z");
  });

  it("Given no scene When #12's page reads it Then Build has no spawns", async () => {
    // Given
    const scenes: OldScene[] = [];

    // When
    const answer = await fakeApi(parseRoute("#work-item/M-12"), scenes).getWorkItem("M-12");

    // Then
    if (answer.kind !== "ok") throw new Error(`#12 answered ${answer.kind}`);
    expect(answer.wire.agents.some((agent) => agent.parent !== undefined)).toBe(false);
    expect(answer.wire.waitingOnSpawns).toBe(0);
  });
});

describe("fakeApi page start", () => {
  it("Given a page started at 14:40 on 23 Nov When #118's page reads it Then its Review run, begun with the page, started then", async () => {
    // Given
    const pageStart = "2026-11-23T14:40:00.000Z";

    // When
    const answer = await fakeApi(parseRoute("#work-item/C-118/back=activity"), [], { pageStart }).getWorkItem("C-118");

    // Then
    if (answer.kind !== "ok") throw new Error(`#118 answered ${answer.kind}`);
    expect(answer.wire.agents.at(-1)).toMatchObject({ station: "review", status: "running", startedAt: pageStart });
  });
});

describe("fakeApi overview world", () => {
  const openAt = async (api: ReturnType<typeof fakeApi>, key: string, station: string) => {
    const map = await api.getFactoryMap(key);
    if (map.kind !== "ok") throw new Error(`${key}'s map answered ${map.kind}`);
    return map.map.workItemWires.filter((item) => item.station === station).map((item) => item.id);
  };

  it("Given the old world asked for the overview When #overview reads core's map Then #118 is at its Review", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview"), [], { overviewWorld: "old" });

    // When
    const atReview = await openAt(api, "core", "review");

    // Then
    expect(atReview).toEqual(["C-118"]);
  });

  it("Given the old world asked for the overview When #overview reads its factories Then they are the old world's floors", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview"), [], { overviewWorld: "old" });

    // When
    const factories = await api.getFactories();

    // Then
    if (factories.kind !== "ok") throw new Error("GET /api/factories answered offline");
    expect(factories.factories.map((f) => f.key)).toEqual(["bugs", "core", "minimal"]);
  });

  it("Given no world asked for When #overview reads its factories Then they are Go's sample's", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview"));

    // When
    const factories = await api.getFactories();

    // Then
    if (factories.kind !== "ok") throw new Error("GET /api/factories answered offline");
    expect(factories.factories.map((f) => f.key)).toEqual(["full", "minimal"]);
  });
});

describe("fakeApi old world one-floor scene", () => {
  const factoryKeys = async (scenes: OldScene[]) => {
    const factories = await fakeApi(parseRoute("#overview"), scenes, { overviewWorld: "old" }).getFactories();
    if (factories.kind !== "ok") throw new Error("GET /api/factories answered offline");
    return factories.factories.map((f) => f.key);
  };

  it.each<[string, OldScene[], string[]]>([
    ["the one-floor scene", ["one-floor"], ["core"]],
    ["no scene", [], ["bugs", "core", "minimal"]],
  ])("Given %s When the old overview reads its factories Then it lists %j", async (_name, scenes, expected) => {
    // Given the scenes of the case

    // When
    const keys = await factoryKeys(scenes);

    // Then
    expect(keys).toEqual(expected);
  });

  it("Given the one-floor scene When the old overview reads core's map Then it still answers core's work items", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview"), ["one-floor"], { overviewWorld: "old" });

    // When
    const map = await api.getFactoryMap("core");

    // Then
    if (map.kind !== "ok") throw new Error(`core's map answered ${map.kind}`);
    expect(map.map.workItemWires.map((wire) => wire.id)).toContain("C-118");
  });
});

describe("fakeApi old world held scene", () => {
  const heldOnCore = async (api: ReturnType<typeof fakeApi>) => {
    const map = await api.getFactoryMap("core");
    if (map.kind !== "ok") throw new Error(`core's map answered ${map.kind}`);
    return map.map.workItemWires.filter((wire) => wire.blockers !== undefined).map((wire) => ({ id: wire.id, blockers: wire.blockers }));
  };

  it("Given the held scene When the old overview reads core's map Then it lists #61 and #62 with their blockers", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=core"), ["held"], { overviewWorld: "old" });

    // When
    const held = await heldOnCore(api);

    // Then
    expect(held).toEqual([
      { id: "C-61", blockers: [12] },
      { id: "C-62", blockers: [12, 14] },
    ]);
  });

  it("Given no scene When the old overview reads core's map Then it lists no held work items", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=core"), [], { overviewWorld: "old" });

    // When
    const held = await heldOnCore(api);

    // Then
    expect(held).toEqual([]);
  });
});

describe("fakeApi old world layout scene", () => {
  it("Given the layout scene When the old overview reads core's layout Then it answers the shaped layout", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=core"), ["overview", "layout"], { overviewWorld: "old" });

    // When
    const layout = await api.getFactoryLayout("core");

    // Then
    expect(layout).toEqual({
      pos: { fix: [640, 372] },
      lines: { "merge>build": { a0: { side: "b", t: 0.5 }, a1: { side: "b", t: 0.5 }, c: [[355, 520], [835, 520]] } },
    });
  });

  it("Given the layout-moved scene When the old overview reads core's layout Then only Fix is moved", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=core"), ["overview", "layout-moved"], { overviewWorld: "old" });

    // When
    const layout = await api.getFactoryLayout("core");

    // Then
    expect(layout).toEqual({ pos: { fix: [640, 372] }, lines: {} });
  });

  it("Given Fix's position PUT on the old overview When core's layout is read again Then it answers what was stored", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=core"), ["overview"], { overviewWorld: "old" });
    await api.saveStationPosition("core", "fix", 100, 200);

    // When
    const layout = await api.getFactoryLayout("core");

    // Then
    expect(layout).toEqual({ pos: { fix: [100, 200] }, lines: {} });
  });

  it("Given no scene When the old overview reads core's layout Then nothing is stored", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=core"), [], { overviewWorld: "old" });

    // When
    const layout = await api.getFactoryLayout("core");

    // Then
    expect(layout).toBeNull();
  });
});

describe("fakeApi old world definition", () => {
  it("Given the old overview When core's station files are read Then they come in Go's format, saved by pull request", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=core"), ["overview"], { overviewWorld: "old" });

    // When
    const result = await api.getStations("core");

    // Then
    if (result.kind !== "ok") throw new Error(`stations answered ${result.kind}`);
    expect(result.files.saveBy).toBe("pull_request");
    expect(result.files.stations.find((f) => f.name === "triage")?.frontMatter).toEqual({
      starts_on: { label: "factory:triage", manual: true },
      time_limit: "10m",
      next: { xs: "build", s: "build", m: "plan", l: "spec", xl: "spec" },
    });
  });

  it("Given the old overview When an edit of core is checked Then the engine finds no problems", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=core"), ["overview"], { overviewWorld: "old" });

    // When
    const result = await api.checkEdit("core", { changes: [{ path: "factories/core/stations/fix.md", content: "---\nnext: end\n---\n" }], deletes: [] });

    // Then
    expect(result).toEqual({ kind: "ok", problems: [] });
  });

  it("Given core with a station added When the draft is checked Then the engine finds the added station's missing next", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=core"), ["overview"], { overviewWorld: "old" });
    const loaded = await api.getStations("core");
    if (loaded.kind !== "ok") throw new Error(`stations answered ${loaded.kind}`);
    const edit = editBody(addStation(loaded.files, "core"), loaded.files);
    if (edit === null) throw new Error("adding a station changed nothing");

    // When
    const result = await api.checkEdit("core", edit);

    // Then
    expect(result).toEqual({
      kind: "ok",
      problems: [{ file: "factories/core/stations/station-1.md", station: "station-1", key: "next", message: "required key is missing" }],
    });
  });
});

describe("oldScenes", () => {
  it.each([
    ["?scene=agents", ["agents"]],
    ["?scene=spawns,agents", ["agents"]],
    ["?scene=prs-only", ["prs-only"]],
    ["?scene=spawns-back", ["spawns-back"]],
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

describe("fakeApi on #activity", () => {
  // The page's day, Mon 23 Nov 2026 at 14:40 local time, as the design's clock has it.
  const PAGE_DAY = new Date(2026, 10, 23, 14, 40);
  const onPageDay = (at: string) => new Date(at).toDateString() === PAGE_DAY.toDateString();
  const localTime = (at: string) => new Date(at).toTimeString().slice(0, 5);

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(PAGE_DAY);
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  const activityOf = async (api: ReturnType<typeof fakeApi>) => {
    const result = await api.getActivity();
    if (result.kind !== "ok") throw new Error(`GET /api/activity answered ${result.kind}`);
    return result.activity;
  };

  it("Given the fixtures page on #activity When its activity is read Then it is the old world's history with today's 10 events on the page's day", async () => {
    // Given
    const api = fakeApi(parseRoute("#activity"));

    // When
    const { events, more } = await activityOf(api);

    // Then
    const today = events.filter((event) => onPageDay(event.at));
    expect(today.map((event) => `${localTime(event.at)} ${event.workItem} ${event.kind} ${event.text}`)).toEqual([
      "14:32 C-118 moved moved from build to review",
      "14:20 C-140 need is waiting for you to merge",
      "14:05 C-39 fail failed at build",
      "13:48 C-127 merged was merged (PR #129)",
      "13:12 M-12 moved moved from triage to build",
      "12:55 B-57 need is waiting for you to merge",
      "12:40 C-121 merged was merged (PR #123)",
      "11:58 B-55 moved moved from triage to build",
      "11:20 C-42 need asks you a question at spec",
      "09:30 C-135 moved moved from spec to plan",
    ]);
    expect(today[0]).toMatchObject({ factory: "core", repo: "acme/web", issueNumber: 118, title: "Prorate seat changes mid-cycle" });
    expect(events).toHaveLength(1171);
    const oldest = new Date(events.at(-1)!.at);
    expect(Math.round((PAGE_DAY.getTime() - oldest.getTime()) / 86_400_000)).toBe(179);
    expect(more).toBe(false);
  });

  it("Given the fixtures page on #activity When a row's work item is read Then it answers that old world work item", async () => {
    // Given
    const api = fakeApi(parseRoute("#activity"));

    // When
    const result = await api.getWorkItem("C-118");

    // Then
    expect(result.kind).toBe("ok");
    if (result.kind === "ok") expect(result.item.title).toBe("Prorate seat changes mid-cycle");
  });

  it("Given the fixtures page on a work item opened from Activity When it is read Then it answers that old world work item", async () => {
    // Given
    const api = fakeApi(parseRoute("#work-item/C-118/back=activity"));

    // When
    const result = await api.getWorkItem("C-118");

    // Then
    expect(result.kind).toBe("ok");
    if (result.kind === "ok") expect(result.item.title).toBe("Prorate seat changes mid-cycle");
  });

  it("Given Go's sample server on #activity When its activity is read Then it is the design world's events on full and minimal", async () => {
    // Given
    const api = goSampleApi(parseRoute("#activity"));

    // When
    const { events } = await activityOf(api);

    // Then
    expect(events.map((event) => `${event.factory} ${event.workItem}`)).toEqual([
      "full w-13", "full w-15", "full w-11", "minimal w-12", "minimal w-12", "full w-1", "minimal w-6",
    ]);
  });
});

describe("fakeApi on a work item addressed as the old world does", () => {
  const detailOf = async (hash: string, id: string) => {
    const result = await fakeApi(parseRoute(hash)).getWorkItem(id);
    if (result.kind !== "ok") throw new Error(`GET /api/work-items/${id} answered ${result.kind}`);
    return result.wire;
  };

  it("Given the fixtures page on #work-item/118 When #118 is read Then it answers the old world's #118 with its six agents", async () => {
    // Given
    const hash = "#work-item/118";

    // When
    const wire = await detailOf(hash, "118");

    // Then
    expect(wire.title).toBe("Prorate seat changes mid-cycle");
    expect(wire.agents.map((agent) => `${agent.station} ${agent.number} ${agent.status} ${agent.startedAt}`)).toEqual([
      "triage 1 done 2026-11-02T09:12:00.000Z",
      "spec 1 done 2026-11-02T09:20:00.000Z",
      "spec_review 1 done 2026-11-02T10:03:00.000Z",
      "plan 1 done 2026-11-02T10:20:00.000Z",
      "build 1 done 2026-11-02T11:30:00.000Z",
      "review 1 running 2026-11-02T14:00:00.000Z",
    ]);
  });

  it("Given the fixtures page on #work-item/118 When #118 is read Then its run names the old world's four sub-issues", async () => {
    // Given
    const hash = "#work-item/118";

    // When
    const wire = await detailOf(hash, "118");

    // Then
    expect(wire.run.entries.map((entry) => (entry.kind === "subissue" ? `#${entry.number} ${entry.action}` : entry.kind))).toEqual([
      "#131 planned",
      "#133 planned",
      "#134 planned",
      "#132 merged",
    ]);
  });

  it("Given the fixtures page on #work-item/C-39 When C-39 is read Then its Build agent failed with the old world's reason", async () => {
    // Given
    const hash = "#work-item/C-39";

    // When
    const wire = await detailOf(hash, "C-39");

    // Then
    expect([wire.agents.at(-1), wire.run.failureReason]).toEqual([
      { station: "build", number: 1, status: "failed", startedAt: "2026-11-02T11:40:00.000Z", endedAt: "2026-11-02T12:06:00.000Z", provider: "claude" },
      "npm test exited with code 1",
    ]);
  });

  it("Given the fixtures page on #work-item/140 When #140 is read Then its Merge waits for the person to approve PR #141", async () => {
    // Given
    const hash = "#work-item/140";

    // When
    const wire = await detailOf(hash, "140");

    // Then
    expect([wire.waitingOn, wire.waitingFor, wire.waitingPr]).toEqual(["github", "person_approval", 141]);
  });

  it("Given the fixtures page on #work-item/999 When #999 is read Then it answers 404", async () => {
    // Given
    const api = fakeApi(parseRoute("#work-item/999"));

    // When
    const result = await api.getWorkItem("999");

    // Then
    expect(result.kind).toBe("not-found");
  });

  it("Given the fixtures page on #work-item/M-9 When its factories are read Then they are the old world's floors", async () => {
    // Given
    const api = fakeApi(parseRoute("#work-item/M-9"));

    // When
    const factories = await api.getFactories();

    // Then
    expect(factories.kind === "ok" && factories.factories.map((f) => f.key)).toEqual(OLD_FACTORIES.map((f) => f.key));
  });
});

describe("fakeApi old world empty scene", () => {
  it("Given the empty scene When the old overview reads minimal's map Then it lists no work items", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=minimal"), ["empty"], { overviewWorld: "old" });

    // When
    const map = await api.getFactoryMap("minimal");

    // Then
    expect(map.kind === "ok" && map.map.workItemWires).toEqual([]);
  });

  it("Given the empty scene When #issues reads its work items Then there are none", async () => {
    // Given
    const api = fakeApi(parseRoute("#issues"), ["empty"]);

    // When
    const list = await api.getWorkItems();

    // Then
    expect(list.kind === "ok" && list.list.wire).toEqual([]);
  });
});

describe("fakeApi on one of Go's sample work items in the old world", () => {
  const api = () => fakeApi(parseRoute("#work-item/w-13/agent=build"), [], { overviewWorld: "old" });

  it("Given the old world asked for When w-13 is read Then it answers Go's sample work item", async () => {
    // Given
    const server = api();

    // When
    const result = await server.getWorkItem("w-13");

    // Then
    expect(result.kind === "ok" && result.wire.title).toBe("Snap guides between frames");
  });

  it("Given the old world asked for When the factories of w-13's page are read Then they are the old world's floors", async () => {
    // Given
    const server = api();

    // When
    const factories = await server.getFactories();

    // Then
    expect(factories.kind === "ok" && factories.factories.map((f) => f.key)).toEqual(OLD_FACTORIES.map((f) => f.key));
  });
});

describe("overviewWorldOf", () => {
  it("Given the old world asked for When the go-floors scene is not named Then the floors answer the old world", () => {
    // Given
    const search = "?scene=empty&world=old";

    // When
    const world = overviewWorldOf(search);

    // Then
    expect(world).toBe("old");
  });

  it("Given the old world asked for When the go-floors scene is named Then the floors answer Go's sample with its Full floor", async () => {
    // Given
    const server = fakeApi(parseRoute("#overview/factory=full/saved"), [], { overviewWorld: overviewWorldOf("?scene=go-floors&world=old") });

    // When
    const map = await server.getFactoryMap("full");

    // Then
    expect(map.kind === "ok" && map.map.name).toBe("Full");
  });

  it("Given the go-floors and empty scenes When the floors read their work items Then Go's sample lists none", async () => {
    // Given
    const server = fakeApi(parseRoute("#overview/factory=minimal"), ["empty"], { overviewWorld: overviewWorldOf("?scene=go-floors,empty&world=old") });

    // When
    const items = await server.getWorkItems();

    // Then
    expect(items.kind === "ok" && items.list.wire).toEqual([]);
  });
});
