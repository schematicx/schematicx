import { expect, test } from "vitest";
import { stationFiles } from "../fixtures/oldDefinitions";
import { FACTORY_STATIONS } from "../fixtures/sample";
import type { StationFile as StationFileWire, StationFiles } from "../issueTypes";
import { draftProblems, startsOnTriggers } from "./draftProblems";

const file = (name: string, frontMatter: Record<string, unknown>, prompt = `${name}.\n`): StationFileWire => ({
  name,
  path: `factories/full/stations/${name}.md`,
  frontMatter,
  prompt,
  raw: "",
});

const TRIAGE = file("triage", { starts_on: { label: "factory:ready" }, next: "build" });

/** Triage starts work and leads to `build`, whose front matter is `frontMatter`; Review and a wait station Sign off follow. */
const withBuild = (frontMatter: Record<string, unknown>, ...more: StationFileWire[]): StationFiles => ({
  stations: [file("build", frontMatter), file("review", { next: "end" }), file("sign-off", { waits_for: "person_approval", next: "end" }, ""), TRIAGE, ...more],
});

const found = (files: StationFiles) => draftProblems(files, "full").map((p) => [p.station ?? null, p.key, p.message]);

test("Given a factory the loader takes When finding its problems Then there are none", () => {
  // Given Build leading to Review, which spawns nothing
  const files = withBuild({ next: "review", spawns: ["review"], tools: ["Edit"] });

  // When finding its problems
  // Then
  expect(found(files)).toEqual([]);
});

test("Given a station without next When finding problems Then next is missing", () => {
  // Given Build without next
  // When finding problems
  // Then
  expect(found(withBuild({}))).toEqual([["build", "next", "required key is missing"]]);
});

test("Given an outcome to a station that does not exist When finding problems Then next names it", () => {
  // Given Build's conflict outcome to buld
  // When finding problems
  // Then
  expect(found(withBuild({ next: { merged: "end", conflict: "buld" } }))).toEqual([["build", "next", "no station buld in factory full"]]);
});

test("Given no station with starts_on When finding problems Then the factory has nothing to start it", () => {
  // Given one station leading to end
  const files = { stations: [file("answer", { next: "end" })] };

  // When finding problems
  // Then the problem is the factory's
  expect(found(files)).toEqual([[null, "starts_on", "no station has starts_on, so nothing can start the factory"]]);
});

test("Given only a manual start When finding problems Then the factory can start", () => {
  // Given a station started on the page
  const files = { stations: [file("answer", { starts_on: { manual: true }, next: "end" })] };

  // When finding problems
  // Then
  expect(found(files)).toEqual([]);
});

test("Given two stations with the same starts_on label When finding problems Then the later one names the label and the first", () => {
  // Given Build and Triage both on factory:ready
  const files = withBuild({ starts_on: { label: "factory:ready" }, next: "review" });

  // When finding problems
  const problems = draftProblems(files, "full");

  // Then Triage, after Build, has the label problem
  expect(problems).toEqual([
    {
      station: "triage",
      key: "starts_on",
      label: "factory:ready",
      rule: "label-used-twice",
      severity: "error",
      message: "label factory:ready also starts station build",
    },
  ]);
});

test.each([
  ["spawn listed as a tool", { next: "review", tools: ["spawn"] }, "tools", "spawn comes with spawns: list the stations under spawns instead"],
  ["a station spawned twice", { next: "review", spawns: ["review", "review"] }, "spawns", "review is listed more than once"],
  ["itself spawned", { next: "review", spawns: ["build"] }, "spawns", "build spawns itself: list other stations"],
  ["an unknown station spawned", { next: "review", spawns: ["implement"] }, "spawns", "no station implement in factory full"],
  ["a wait station spawned", { next: "review", spawns: ["sign-off"] }, "spawns", "sign-off is a wait station: it has no agent to spawn"],
])("Given %s When finding problems Then the spawn rule names it", (_, frontMatter, key, message) => {
  // Given Build with the spawn setting
  // When finding problems
  // Then
  expect(found(withBuild(frontMatter))).toEqual([["build", key, message]]);
});

test("Given a wait station with outcomes, tools, starts_on, a model, a provider and spawns When finding problems Then each is refused", () => {
  // Given Hold, a wait station with agent settings
  const hold = file("hold", {
    waits_for: "pr_merged",
    next: { merged: "end" },
    tools: ["Bash"],
    starts_on: { schedule: "@daily" },
    model: "claude-opus-5-5",
    provider: "claude",
    spawns: ["review"],
  }, "");

  // When finding problems
  // Then each agent setting is refused
  expect(found(withBuild({ next: "review" }, hold))).toEqual([
    ["hold", "spawns", "a wait station has no agent to spawn helpers"],
    ["hold", "next", "a wait station has no agent to name an outcome: next is one station or end"],
    ["hold", "tools", "a wait station has no agent to use tools"],
    ["hold", "starts_on", "a wait station has no agent to start: a work item only waits there"],
    ["hold", "model", "a wait station has no agent to run a model"],
    ["hold", "provider", "a wait station runs no agent, so provider does nothing"],
  ]);
});

test("Given a codex station with Edit and Bash When finding problems Then each writing tool is refused", () => {
  // Given Build on codex with Edit, Bash and read_pr
  const files = withBuild({ next: "review", provider: "codex", tools: ["Edit", "Bash", "read_pr"] });

  // When finding problems
  // Then Edit and Bash are named
  expect(found(files)).toEqual([
    ["build", "tools", "provider codex runs read-only, so tools cannot list Edit"],
    ["build", "tools", "provider codex runs read-only, so tools cannot list Bash"],
  ]);
});

test("Given core and minimal as the old world serves them When finding their problems Then there are none", () => {
  // Given each factory's station files in Go's format
  const factories = ["core", "minimal"] as const;

  // When finding their problems
  const problems = factories.flatMap((key) => draftProblems(stationFiles(key)!, key));

  // Then
  expect(problems).toEqual([]);
});

test("Given starts_on with a label, a schedule and manual When reading its triggers Then each is a trigger in that order", () => {
  // Given
  const frontMatter = { starts_on: { manual: true, schedule: "@daily", label: "factory:ready" } };

  // When
  const triggers = startsOnTriggers(frontMatter);

  // Then
  expect(triggers).toEqual([{ kind: "issue", labels: ["factory:ready"] }, { kind: "schedule", schedule: "@daily" }, { kind: "manual" }]);
});

test("Given the old list form of starts_on When reading its triggers Then Go starts nothing on it", () => {
  // Given
  const frontMatter = { starts_on: [{ issue: { labels: ["factory:triage"] } }, "manual"] };

  // When
  const triggers = startsOnTriggers(frontMatter);

  // Then
  expect(triggers).toEqual([]);
});

test("Given Go's Full and minimal examples as the server answers them When finding their problems Then there are none", () => {
  // Given each factory's station files from Go's sample
  const factories = ["full", "minimal"];

  // When finding their problems
  const problems = factories.flatMap((key) => draftProblems(FACTORY_STATIONS[key]!, key));

  // Then
  expect(problems).toEqual([]);
});
