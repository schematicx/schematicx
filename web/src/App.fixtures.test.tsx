import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { App } from "./App";
import { fakeApi } from "./fixtures/fakeApi";
import { parseRoute } from "./router";

afterEach(() => {
  cleanup();
  window.location.hash = "";
});

// Opens `hash` against the fixtures' server, whose w-1 went Build, Review, then back to Build.
function renderFixtures(hash: string) {
  window.location.hash = hash;
  render(<App api={fakeApi(parseRoute(hash))} />);
}

test("Given the fixtures' w-1 with three visits When its page opens Then each Timeline row shows its own visit's times", async () => {
  // Given
  const hash = "#work-item/w-1";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(screen.getAllByTestId("tl-agent")).toHaveLength(3));
  const rows = screen.getAllByTestId("tl-agent").map((row) => row.textContent);
  expect(rows).toEqual(["10:00Build (1)20m 00s", "10:20Review10m 00s", "10:30Build (2)2m 10s · now"]);
});

test("Given a station with two agents When the chat address names the station alone Then the newest agent's chat opens", async () => {
  // Given
  const hash = "#work-item/w-1/agent=build";

  // When
  renderFixtures(hash);

  // Then
  expect((await screen.findByTestId("agent-title")).textContent).toBe("Build (2)");
  expect(screen.getByTestId("work-item-handoff")).toBeTruthy();
});

test("Given a station with two agents When the chat address names agent 1 Then its chat opens from the agent endpoint", async () => {
  // Given
  const hash = "#work-item/w-1/agent=build-1";

  // When
  renderFixtures(hash);

  // Then
  expect((await screen.findByTestId("agent-title")).textContent).toBe("Build (1)");
  expect(screen.getByTestId("work-item-output").textContent).toContain("Added a confirm dialog that names the project.");
  expect(screen.queryByTestId("work-item-handoff")).toBeNull();
});

test("Given a station with two agents When the chat address names an agent it never had Then the not-found page shows", async () => {
  // Given
  const hash = "#work-item/w-1/agent=build-9";

  // When
  renderFixtures(hash);

  // Then
  expect(await screen.findByTestId("work-item-not-found")).toBeTruthy();
});
