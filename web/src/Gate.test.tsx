import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { StrictMode } from "react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { createApi, type Api } from "./api";
import { Gate } from "./Gate";
import { strictFetch, type RouteTable, type SentRequest } from "./lib/strictFetch";

const TOKEN_REFUSED = "That sign-in link did not work. Open the newest link the server printed when it started.";
const NO_PASSWORD = "No password is set yet. Open the sign-in link the server printed when it started.";

// An Api over a fixed route table that records every request it is sent.
function server(routes: RouteTable): { api: Api; sent: SentRequest[] } {
  const sent: SentRequest[] = [];
  const answer = strictFetch(routes);
  const api = createApi((path, init) => {
    sent.push({ method: init?.method ?? "GET", path, body: init?.body === undefined ? undefined : JSON.parse(String(init.body)) });
    return answer(path, init);
  });
  return { api, sent };
}

const posts = (sent: SentRequest[]) => sent.filter((request) => request.method === "POST");

function renderGate(api: Api) {
  return render(<Gate api={api}>{(signOut) => <button onClick={signOut}>The page</button>}</Gate>);
}

beforeEach(() => {
  window.history.replaceState(null, "", "/");
});

afterEach(cleanup);

describe("signing in with the sign-in link", () => {
  it("Given #t=good and a server that accepts it When the page loads Then the page shows, the token was posted and the hash is empty", async () => {
    // Given
    window.history.replaceState(null, "", "/#t=good");
    const { api, sent } = server({ "GET /api/session": { status: 401 }, "POST /api/session": { status: 204 } });

    // When
    renderGate(api);

    // Then
    expect(await screen.findByRole("button", { name: "The page" })).toBeTruthy();
    expect(posts(sent)).toEqual([{ method: "POST", path: "/api/session", body: { token: "good" } }]);
    expect(window.location.hash).toBe("");
  });

  it("Given a token in the address with a query When the page loads Then the token is removed and the query kept", async () => {
    // Given
    window.history.replaceState(null, "", "/?x=1#t=good");
    const { api } = server({ "GET /api/session": { status: 401 }, "POST /api/session": { status: 204 } });

    // When
    renderGate(api);
    await screen.findByRole("button", { name: "The page" });

    // Then
    expect(window.location.pathname + window.location.search + window.location.hash).toBe("/?x=1");
  });

  it("Given #t=bad and a server that refuses it When the page loads Then it says the link did not work and has no form", async () => {
    // Given
    window.history.replaceState(null, "", "/#t=bad");
    const { api } = server({ "GET /api/session": { status: 401 }, "POST /api/session": { status: 401 } });

    // When
    const { container } = renderGate(api);

    // Then
    expect(await screen.findByText(TOKEN_REFUSED)).toBeTruthy();
    expect(screen.getByText(NO_PASSWORD)).toBeTruthy();
    expect(container.querySelector("input, form")).toBeNull();
  });

  it("Given a token under StrictMode When the page loads Then the token is posted once", async () => {
    // Given
    window.history.replaceState(null, "", "/#t=good");
    const { api, sent } = server({ "GET /api/session": { status: 401 }, "POST /api/session": { status: 204 } });

    // When
    render(
      <StrictMode>
        <Gate api={api}>{() => <p>The page</p>}</Gate>
      </StrictMode>,
    );
    await screen.findByText("The page");

    // Then
    expect(posts(sent)).toHaveLength(1);
  });

  it("Given the page is shown after a sign-in link When the api changes Then the token is not redeemed again", async () => {
    // Given
    window.history.replaceState(null, "", "/#t=good");
    const routes: RouteTable = { "GET /api/session": { status: 401 }, "POST /api/session": { status: 204 } };
    const first = server(routes);
    const { rerender } = renderGate(first.api);
    await screen.findByRole("button", { name: "The page" });
    const second = server(routes);

    // When
    rerender(<Gate api={second.api}>{() => <button>The page</button>}</Gate>);

    // Then
    expect(screen.getByRole("button", { name: "The page" })).toBeTruthy();
    expect([posts(first.sent).length, second.sent.length]).toEqual([1, 0]);
  });
});

describe("without a sign-in link", () => {
  it("Given no token and no session When the page loads Then only the printed-link note shows and nothing is posted", async () => {
    // Given
    const { api, sent } = server({ "GET /api/session": { status: 401 } });

    // When
    const { container } = renderGate(api);

    // Then
    expect(await screen.findByText(NO_PASSWORD)).toBeTruthy();
    expect([...container.querySelectorAll("p")].map((p) => p.textContent)).toEqual([NO_PASSWORD]);
    expect(container.querySelector("input, form")).toBeNull();
    expect(posts(sent)).toEqual([]);
  });

  it("Given an existing session When the page loads Then the page shows without posting anything", async () => {
    // Given
    const { api, sent } = server({ "GET /api/session": { status: 204 } });

    // When
    renderGate(api);

    // Then
    expect(await screen.findByRole("button", { name: "The page" })).toBeTruthy();
    expect(posts(sent)).toEqual([]);
  });

  it("Given a session check that has not answered When the page loads Then it says it is connecting", () => {
    // Given
    const { api } = server({ "GET /api/session": () => new Promise(() => {}) });

    // When
    renderGate(api);

    // Then
    expect(screen.getByText("Connecting…")).toBeTruthy();
  });
});

describe("a session that ends while the page is open", () => {
  it("Given the page and a session the server has since ended When it signs out Then the printed-link note replaces the page", async () => {
    // Given
    let sessionChecks = 0;
    const { api } = server({ "GET /api/session": () => ({ status: sessionChecks++ === 0 ? 204 : 401 }) });
    renderGate(api);
    const page = await screen.findByRole("button", { name: "The page" });

    // When
    fireEvent.click(page);

    // Then
    expect(await screen.findByText(NO_PASSWORD)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "The page" })).toBeNull();
  });

  it("Given the page and a session the server still holds When it signs out Then the page stays", async () => {
    // Given
    const { api, sent } = server({ "GET /api/session": { status: 204 } });
    renderGate(api);
    const page = await screen.findByRole("button", { name: "The page" });

    // When
    fireEvent.click(page);

    // Then
    await waitFor(() => expect(sent.filter((request) => request.path === "/api/session")).toHaveLength(2));
    await act(async () => {});
    expect(screen.getByRole("button", { name: "The page" })).toBeTruthy();
    expect(screen.queryByText(NO_PASSWORD)).toBeNull();
  });
});
