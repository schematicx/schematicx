import assert from "node:assert/strict";
import { test } from "node:test";
import states, { FRAME, targets } from "./states/app.mjs";

test("Given the app.html state set When each state's exemptions are read Then every state exempts the whole frame", () => {
  // Given
  const frame = FRAME;

  // When
  const lacking = states.filter((state) => !frame.every((name) => state.exempt?.includes(name))).map((state) => state.name);

  // Then
  assert.deepEqual([frame, lacking], [["sidebar", "top-bar"], []]);
});

test("Given the frame exemptions When their targets are looked up Then each names a target of the state set", () => {
  // Given
  const frame = FRAME;

  // When
  const unknown = frame.filter((name) => typeof targets[name] !== "function");

  // Then
  assert.deepEqual(unknown, []);
});

test("Given the edit states When their exemptions are read Then the edit tip stays exempt beside the frame", () => {
  // Given
  const edit = states.find((state) => state.name === "edit");

  // When
  const exempt = edit?.exempt;

  // Then
  assert.deepEqual(exempt, ["sidebar", "top-bar", "tip"]);
});

test("Given the states the Issues page's port replaced When the app.html state set is read Then none of them is in it", () => {
  // Given
  const replaced = ["work-items", "work-items-search", "work-items-search-empty"];

  // When
  const kept = states.filter((state) => replaced.includes(state.name)).map((state) => state.name);

  // Then
  assert.deepEqual(kept, []);
});

test("Given Go's empty list and GitHub error When the app.html state set is read Then both are still compared, with the frame exempt", () => {
  // Given
  const names = ["work-items-empty", "work-items-github-error"];

  // When
  const found = names.map((name) => states.find((state) => state.name === name)).map((state) => [state?.name, state?.expect, state?.exempt]);

  // Then
  assert.deepEqual(found, [
    ["work-items-empty", "work-items-empty", FRAME],
    ["work-items-github-error", "work-items-github-error", FRAME],
  ]);
});
