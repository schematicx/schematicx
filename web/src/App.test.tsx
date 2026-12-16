import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { createApi } from "./api";
import { App } from "./App";
import { strictFetch, type RouteTable } from "./lib/strictFetch";

const TOKEN = "sxk_8f3a1c9e7b2d4f60a5e1c3b7";

afterEach(cleanup);

function renderApp(routes: RouteTable) {
  render(<App api={createApi(strictFetch(routes))} />);
}

async function pasteAndContinue(token: string) {
  const input = await screen.findByTestId("token-input");
  fireEvent.change(input, { target: { value: token } });
  fireEvent.click(screen.getByTestId("token-continue"));
}

test("Given no session When the app loads Then it shows the token card", async () => {
  // Given
  const routes: RouteTable = { "GET /api/session": { status: 401 } };

  // When
  renderApp(routes);

  // Then
  expect(await screen.findByTestId("token-card")).toBeTruthy();
});

test("Given a session When the app loads Then it shows the app", async () => {
  // Given
  const routes: RouteTable = { "GET /api/session": { status: 204 } };

  // When
  renderApp(routes);

  // Then
  expect(await screen.findByTestId("sidebar")).toBeTruthy();
});

test("Given a server that accepts the token When Continue is pressed Then the app shows", async () => {
  // Given
  renderApp({
    "GET /api/session": { status: 401 },
    "POST /api/session": (request) => ({ status: (request.body as { token: string }).token === TOKEN ? 204 : 401 }),
  });

  // When
  await pasteAndContinue(TOKEN);

  // Then
  expect(await screen.findByTestId("sidebar")).toBeTruthy();
});

test("Given a server that refuses the token When Continue is pressed Then it says the token is not valid", async () => {
  // Given
  renderApp({ "GET /api/session": { status: 401 }, "POST /api/session": { status: 401 } });

  // When
  await pasteAndContinue(TOKEN);

  // Then
  expect((await screen.findByTestId("token-error")).textContent).toBe("That token is not valid.");
});

test("Given a refused token When the error shows Then the pasted token stays in the field", async () => {
  // Given
  renderApp({ "GET /api/session": { status: 401 }, "POST /api/session": { status: 401 } });

  // When
  await pasteAndContinue(TOKEN);
  await screen.findByTestId("token-error");

  // Then
  expect((screen.getByTestId("token-input") as HTMLInputElement).value).toBe(TOKEN);
});

test("Given a locked-out server When Continue is pressed Then it shows the server's minutes and disables Continue", async () => {
  // Given
  renderApp({
    "GET /api/session": { status: 401 },
    "POST /api/session": { status: 429, body: { retryAfterMinutes: 5 } },
  });

  // When
  await pasteAndContinue(TOKEN);

  // Then
  expect((await screen.findByTestId("token-error")).textContent).toBe("Too many attempts. Try again in 5 minutes.");
  expect((screen.getByTestId("token-continue") as HTMLButtonElement).disabled).toBe(true);
});

test("Given an unreachable server When Continue is pressed Then it says the server could not be reached", async () => {
  // Given
  renderApp({ "GET /api/session": { status: 401 }, "POST /api/session": "network down" });

  // When
  await pasteAndContinue(TOKEN);

  // Then
  expect((await screen.findByTestId("token-error")).textContent).toBe("The server could not be reached. Try again.");
});
