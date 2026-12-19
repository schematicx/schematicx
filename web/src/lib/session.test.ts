import { describe, expect, it } from "vitest";
import { createApi } from "../api";
import { readSession, signInWithToken, tokenFrom } from "./session";
import { strictFetch, type RouteTable, type SentRequest } from "./strictFetch";

const apiOver = (routes: RouteTable) => createApi(strictFetch(routes));

describe("tokenFrom", () => {
  it("Given a t key after another fragment key When reading Then the t value is the token", () => {
    // Given
    const hash = "#x=1&t=tok";

    // When
    const token = tokenFrom(hash);

    // Then
    expect(token).toBe("tok");
  });

  it("Given only another fragment key When reading Then there is no token", () => {
    // Given
    const hash = "#x=1";

    // When
    const token = tokenFrom(hash);

    // Then
    expect(token).toBeNull();
  });

  it("Given an empty hash When reading Then there is no token", () => {
    // Given
    const hash = "";

    // When
    const token = tokenFrom(hash);

    // Then
    expect(token).toBeNull();
  });
});

describe("readSession", () => {
  it.each([
    [204, true],
    [401, false],
  ])("Given GET /api/session answers %i When reading Then signed in is %s", async (status, signedIn) => {
    // Given
    const api = apiOver({ "GET /api/session": { status } });

    // When
    const state = await readSession(api);

    // Then
    expect(state).toBe(signedIn);
  });

  it.each([["network down" as const], [{ status: 500 }]])("Given a server that answers %j When reading Then return null", async (answer) => {
    // Given
    const api = apiOver({ "GET /api/session": answer });

    // When
    const state = await readSession(api);

    // Then
    expect(state).toBeNull();
  });
});

describe("signInWithToken", () => {
  it("Given a token the server accepts When signing in Then post it as JSON and report success", async () => {
    // Given
    const sent: SentRequest[] = [];
    const api = apiOver({
      "POST /api/session": (request) => {
        sent.push(request);
        return { status: 204 };
      },
    });

    // When
    const ok = await signInWithToken("abc123", api);

    // Then
    expect([ok, sent]).toEqual([true, [{ method: "POST", path: "/api/session", body: { token: "abc123" } }]]);
  });

  it.each([[{ status: 401 }], [{ status: 429, body: { retryAfterMinutes: 12 } }], ["network down" as const]])(
    "Given a server that answers %j When signing in Then report failure",
    async (answer) => {
      // Given
      const api = apiOver({ "POST /api/session": answer });

      // When
      const ok = await signInWithToken("wrong", api);

      // Then
      expect(ok).toBe(false);
    },
  );
});
