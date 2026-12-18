import { expect, test } from "vitest";
import { agentLabel, agentName, agentParam, chatAgent, findAgent, handedFrom, otherAgent, parentLabel } from "./agents";

const BUILD_1 = { station: "Build", number: 1 };
const REVIEW_1 = { station: "Review", number: 1 };
const BUILD_2 = { station: "Build", number: 2 };
const AGENTS = [BUILD_1, REVIEW_1, BUILD_2];

test("Given a station with one agent When naming it Then the name is the station alone", () => {
  // Given
  const agents = AGENTS;

  // When
  const name = agentName(agents, REVIEW_1);

  // Then
  expect(name).toBe("Review");
});

test("Given a station with two agents When naming each Then each name carries its number", () => {
  // Given
  const agents = AGENTS;

  // When
  const names = [agentName(agents, BUILD_1), agentName(agents, BUILD_2)];

  // Then
  expect(names).toEqual(["Build (1)", "Build (2)"]);
});

test("Given the lower-case station keys the server sends When naming the agents Then each reads with a capital", () => {
  // Given
  const agents = [
    { station: "code_review", number: 1 },
    { station: "review", number: 1 },
    { station: "review", number: 2 },
  ];

  // When
  const names = agents.map((agent) => agentName(agents, agent));

  // Then
  expect(names).toEqual(["Code review", "Review (1)", "Review (2)"]);
});

test("Given agents build 1, review 1 and build 2 When addressing each Then build carries its number and review does not", () => {
  // Given
  const agents = AGENTS;

  // When
  const params = agents.map((agent) => agentParam(agents, agent));

  // Then
  expect(params).toEqual(["build-1", "review", "build-2"]);
});

test("Given agents build 1, review 1 and build 2 When finding build-2 and review Then each finds its agent", () => {
  // Given
  const agents = AGENTS;

  // When
  const found = [findAgent(agents, "build-2"), findAgent(agents, "review")];

  // Then
  expect(found).toEqual([BUILD_2, REVIEW_1]);
});

test("Given a station with two agents When finding it without a number Then no agent is found", () => {
  // Given
  const agents = AGENTS;

  // When
  const found = findAgent(agents, "build");

  // Then
  expect(found).toBeUndefined();
});

test("Given a station with two agents When an address names the station alone Then it names the newest agent there", () => {
  // Given
  const agents = AGENTS;

  // When
  const agent = chatAgent(agents, "build");

  // Then
  expect(agent).toBe(BUILD_2);
});

test("Given a station with one agent When an address names it with its number Then it names that agent", () => {
  // Given
  const agents = AGENTS;

  // When
  const agent = chatAgent(agents, "review-1");

  // Then
  expect(agent).toBe(REVIEW_1);
});

test("Given a station with two agents When an address names a number it never had Then it names no agent", () => {
  // Given
  const agents = AGENTS;

  // When
  const agent = chatAgent(agents, "build-9");

  // Then
  expect(agent).toBeUndefined();
});

test("Given agents before the one shown When asking who handed it in Then it is the latest of them that finished done", () => {
  // Given
  const agents = [
    { ...BUILD_1, status: "done" as const },
    { ...REVIEW_1, status: "done" as const },
    { station: "Docs", number: 1, status: "failed" as const },
    { ...BUILD_2, status: "running" as const },
  ];

  // When
  const from = handedFrom(agents, agents[3]!);

  // Then
  expect(from).toBe(agents[1]);
});

const SPAWNED = { station: "implement", number: 1, parent: { station: "build", number: 1 }, title: "Add the snap maths" };

test("Given a spawned agent When labelling it Then the label is its station and its title", () => {
  // Given
  const agents = [{ station: "build", number: 1 }, SPAWNED];

  // When
  const label = agentLabel(agents, SPAWNED);

  // Then
  expect(label).toBe("Implement · Add the snap maths");
});

test("Given an agent on the main line When labelling it Then the label is its name", () => {
  // Given
  const agents = [{ station: "build", number: 1 }, SPAWNED];

  // When
  const label = agentLabel(agents, agents[0]!);

  // Then
  expect(label).toBe("Build");
});

test("Given a spawned agent When naming its parent Then it points back at the spawner's name", () => {
  // Given
  const agents = [{ station: "build", number: 1 }, { station: "review", number: 1 }, { station: "build", number: 2 }];
  const spawned = { ...SPAWNED, parent: { station: "build", number: 2 } };

  // When
  const label = parentLabel([...agents, spawned], spawned);

  // Then
  expect(label).toBe("← Build (2)");
});

test("Given an agent on the main line When naming its parent Then it has none", () => {
  // Given
  const agents = [{ station: "build", number: 1 }];

  // When
  const label = parentLabel(agents, agents[0]!);

  // Then
  expect(label).toBeUndefined();
});

test("Given a station with two agents When asking for the other agent of the newest Then it is the one before it", () => {
  // Given
  const agents = AGENTS;

  // When
  const other = otherAgent(agents, BUILD_2);

  // Then
  expect(other).toBe(BUILD_1);
});

test("Given a station with two agents When asking for the other agent of an older one Then it is the newest", () => {
  // Given
  const agents = AGENTS;

  // When
  const other = otherAgent(agents, BUILD_1);

  // Then
  expect(other).toBe(BUILD_2);
});

test("Given a station with one agent When asking for its other agent Then there is none", () => {
  // Given
  const agents = AGENTS;

  // When
  const other = otherAgent(agents, REVIEW_1);

  // Then
  expect(other).toBeUndefined();
});
