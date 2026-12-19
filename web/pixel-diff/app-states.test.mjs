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

test("Given the states the definition editor's port replaced When the app.html state set is read Then none of them is in it", () => {
  // Given every edit state but edit-saved, which saves against Go's server and stays on app.html
  const isEdit = (name) => (name === "edit" || name.startsWith("edit-")) && name !== "edit-saved";

  // When
  const kept = states.filter((state) => isEdit(state.name)).map((state) => state.name);

  // Then
  assert.deepEqual(kept, []);
});

test("Given the editor saving on Go When the app.html state set is read Then edit-saved is compared there", () => {
  // Given
  const name = "edit-saved";

  // When
  const kept = states.filter((state) => state.name === name).map((state) => state.name);

  // Then
  assert.deepEqual(kept, [name]);
});

test("Given the states the Issues page's port replaced When the app.html state set is read Then none of them is in it", () => {
  // Given
  const replaced = ["work-items", "work-items-search", "work-items-search-empty"];

  // When
  const kept = states.filter((state) => replaced.includes(state.name)).map((state) => state.name);

  // Then
  assert.deepEqual(kept, []);
});

test("Given Go's empty list When the app.html state set is read Then it is still compared, with the frame exempt", () => {
  // Given
  const name = "work-items-empty";

  // When
  const state = states.find((s) => s.name === name);

  // Then
  assert.deepEqual([state?.name, state?.expect, state?.exempt], ["work-items-empty", "work-items-empty", FRAME]);
});

test("Given the GitHub error line on the old Issues page When the app.html state set is read Then it is still compared, with the frame exempt", () => {
  // Given
  const name = "work-items-github-error";

  // When
  const state = states.find((s) => s.name === name);

  // Then
  assert.deepEqual([state?.name, state?.expect, state?.exempt], ["work-items-github-error", "work-items-github-error", FRAME]);
});

test("Given the token page drawn by the design app When the app.html state set is read Then no token state is compared there", () => {
  // Given
  const isToken = (name) => name === "token" || name.startsWith("token-");

  // When
  const kept = states.filter((state) => isToken(state.name)).map((state) => state.name);

  // Then
  assert.deepEqual(kept, []);
});
