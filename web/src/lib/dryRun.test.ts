import { expect, test } from "vitest";
import type { StationFiles } from "./draftMap";
import { editOf, localProblems, mergeProblems } from "./dryRun";

const file = (name: string, raw: string) => ({ name, path: `factories/full/stations/${name}.md`, frontMatter: {}, prompt: "", raw });
const BASE: StationFiles = { stations: [file("build", "---\nnext: end\n---\nBuild.\n"), file("triage", "---\nnext: build\n---\nTriage.\n")] };

test("Given a draft with one file changed and one removed When making its edit Then it writes the one and deletes the other", () => {
  // Given Build's text changed and Triage removed
  const draft = { stations: [file("build", "---\nnext: end\n---\nBuild more.\n")] };

  // When making the edit
  const edit = editOf(draft, BASE);

  // Then Build is written whole and Triage deleted
  expect(edit).toEqual({
    changes: [{ path: "factories/full/stations/build.md", content: "---\nnext: end\n---\nBuild more.\n" }],
    deletes: ["factories/full/stations/triage.md"],
  });
});

test("Given a draft equal to the loaded files When making its edit Then there is none", () => {
  // Given the files as loaded
  // When making the edit
  const edit = editOf(BASE, BASE);

  // Then there is nothing to send
  expect(edit).toBeNull();
});

test("Given a file whose front matter is never closed When finding local problems Then it is one, naming the line", () => {
  // Given Triage's text without its closing fence
  const draft = { stations: [BASE.stations[0]!, file("triage", "---\nnext: build\n")] };

  // When finding local problems
  const problems = localProblems(draft);

  // Then Triage has one
  expect(problems).toEqual([{ file: "factories/full/stations/triage.md", station: "triage", message: "line 1: Front matter is not closed with ---" }]);
});

test("Given a local problem on Triage When merging the engine's Then the engine's on Triage are dropped and the others kept", () => {
  // Given a local problem on Triage, and the engine's on Triage, Merge and the factory
  const local = [{ file: "t.md", station: "triage", message: "line 1: unreadable" }];
  const engine = [
    { file: "t.md", station: "triage", message: "yaml: bad" },
    { file: "m.md", station: "merge", key: "next", message: "no station buld" },
    { file: "factory.yaml", message: "letter F is taken" },
  ];

  // When merging them
  const problems = mergeProblems(local, engine);

  // Then the local one comes first and the engine's other ones follow
  expect(problems).toEqual([local[0], engine[1], engine[2]]);
});

test("Given a problem found in the draft that the engine names too When merging Then it shows once, in the engine's place, with its label", () => {
  // Given the engine's problems on Triage and Merge, and the draft's label problem on Triage and its own on Build
  const engine = [
    { file: "t.md", station: "triage", key: "starts_on.label", message: "label factory:ready also starts station build" },
    { file: "m.md", station: "merge", key: "next", message: "no station buld in factory full" },
  ];
  const label = { file: "t.md", station: "triage", key: "starts_on", label: "factory:ready", message: "label factory:ready also starts station build" };
  const build = { file: "b.md", station: "build", key: "tools", message: "provider codex runs read-only, so tools cannot list Bash" };

  // When merging them
  const problems = mergeProblems([], engine, [build, label]);

  // Then the engine's order holds, Triage's carries its label, and Build's follows
  expect(problems).toEqual([label, engine[1], build]);
});
