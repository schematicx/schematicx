import { expect, test } from "vitest";
import { agentName, agentParam, findAgent } from "./agents";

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
