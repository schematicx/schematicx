import assert from "node:assert/strict";
import { test } from "node:test";
import states, { FRAME, targets } from "./states/app.mjs";
import oldStates from "./states/old-client.mjs";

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

test("Given the states the definition editor's port replaced When the app.html state set is read Then none of them is in it", () => {
  // Given every edit state but edit-saved, Go's Saved banner, which the design app draws as Go does
  const isEdit = (name) => (name === "edit" || name.startsWith("edit-")) && name !== "edit-saved";

  // When
  const kept = states.filter((state) => isEdit(state.name)).map((state) => state.name);

  // Then
  assert.deepEqual(kept, []);
});

test("Given the states the Issues page's port replaced When the app.html state set is read Then none of them is in it", () => {
  // Given
  const replaced = ["work-items", "work-items-search", "work-items-search-empty"];

  // When
  const kept = states.filter((state) => replaced.includes(state.name)).map((state) => state.name);

  // Then
  assert.deepEqual(kept, []);
});

test("Given the token page drawn by the design app When the app.html state set is read Then no token state is compared there", () => {
  // Given
  const isToken = (name) => name === "token" || name.startsWith("token-");

  // When
  const kept = states.filter((state) => isToken(state.name)).map((state) => state.name);

  // Then
  assert.deepEqual(kept, []);
});

test("Given the app.html state set When its states are read Then only Go's screens the old client never had are left", () => {
  // Given
  const goScreens = [
    "work-items-empty",
    "work-items-github-error",
    "work-item-not-found",
    "work-item-long-output",
    "offline-banner",
    "overview-empty",
    "work-item-from-overview",
    "edit-saved",
  ];

  // When
  const left = states.map((state) => state.name);

  // Then
  assert.deepEqual(left.toSorted(), goScreens.toSorted());
});

test("Given the app.html state set When the old client's state set is read Then each app.html state has a ported state of its name", () => {
  // Given
  const ported = new Set(oldStates.map((state) => state.name));

  // When
  const unported = states.filter((state) => !ported.has(state.name)).map((state) => state.name);

  // Then
  assert.deepEqual(unported, []);
});
