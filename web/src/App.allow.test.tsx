import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { createApi } from "./api";
import { App } from "./App";
import { strictFetch, type Answer, type RouteTable, type SentRequest } from "./lib/strictFetch";
import type { OAuthRequestResponse } from "./types";

afterEach(() => {
  cleanup();
  window.location.hash = "";
});

const REQUEST: OAuthRequestResponse = {
  appName: "Claude Code",
  redirectUri: "http://localhost:53682/callback",
  valid: true,
  defaultDays: 30,
  maxDays: 365,
  tools: [],
};

// Opens `#allow/request=r-1` signed in, against a server that holds `request` and answers a POST with `answer`.
// `posted` collects each answer's body, `redirects` each URL the page sent the browser to.
function openAllow(request: Answer, answer: Answer = { status: 200, body: { redirect: "http://localhost:53682/callback?code=c-1&state=s" } }) {
  const posted: unknown[] = [];
  const redirects: string[] = [];
  const routes: RouteTable = {
    "GET /api/session": { status: 204 },
    "GET /api/oauth/requests/r-1": request,
    "POST /api/oauth/requests/r-1": ({ body }: SentRequest) => {
      posted.push(body);
      return answer;
    },
  };
  window.location.hash = "#allow/request=r-1";
  render(<App api={createApi(strictFetch(routes))} redirect={(url) => redirects.push(url)} />);
  return { posted, redirects };
}

test("Given a live request When a name, Read and write and 7 days are picked and Allow is clicked Then they are posted and the browser follows the redirect", async () => {
  // Given a live request from Claude Code
  const { posted, redirects } = openAllow({ status: 200, body: REQUEST });
  const name = await screen.findByTestId("allow-name");

  // When the owner names it, picks Read and write and 7 days, and allows
  fireEvent.change(name, { target: { value: "Claude on the desk" } });
  fireEvent.click(screen.getByTestId("allow-level-write"));
  fireEvent.click(screen.getByTestId("allow-expiry-7"));
  fireEvent.click(screen.getByTestId("allow-allow"));

  // Then the choice is posted, the connected page shows and the browser goes to the answered redirect
  await screen.findByTestId("allow-allowed");
  expect(posted).toEqual([
    {
      allow: true,
      name: "Claude on the desk",
      tools: ["factory_status", "list_work_items", "get_work_item", "read_run", "activity", "retry", "reply", "stop_run", "pause", "resume", "refresh_issue"],
      days: 7,
    },
  ]);
  expect(redirects).toEqual(["http://localhost:53682/callback?code=c-1&state=s"]);
});

test("Given a live request When Deny is clicked Then a refusal is posted and the not-connected page shows", async () => {
  // Given a live request whose server answers the refusal with the client's error redirect
  const { posted, redirects } = openAllow({ status: 200, body: REQUEST }, { status: 200, body: { redirect: "http://localhost:53682/callback?error=access_denied&state=s" } });

  // When the owner denies it
  fireEvent.click(await screen.findByTestId("allow-deny"));

  // Then only the refusal is posted and the browser goes to the error redirect
  await screen.findByTestId("allow-denied");
  expect(posted).toEqual([{ allow: false }]);
  expect(redirects).toEqual(["http://localhost:53682/callback?error=access_denied&state=s"]);
});

test("Given a request the server says is gone When the page opens Then the invalid page shows", async () => {
  // Given a request answered with 410

  // When the page opens
  openAllow({ status: 410, body: { error: "the request was answered already or has expired" } });

  // Then it shows that the request can't be used
  expect(await screen.findByTestId("allow-invalid")).toBeTruthy();
});

test("Given a request no longer valid When the page opens Then the invalid page shows", async () => {
  // Given a request the server marks as not valid

  // When the page opens
  openAllow({ status: 200, body: { ...REQUEST, valid: false } });

  // Then it shows that the request can't be used
  expect(await screen.findByTestId("allow-invalid")).toBeTruthy();
});

test("Given a request that expires while open When Allow is clicked Then the invalid page shows and the browser stays", async () => {
  // Given a live request whose answer finds it expired
  const { redirects } = openAllow({ status: 200, body: REQUEST }, { status: 410, body: { error: "expired" } });
  fireEvent.click(await screen.findByTestId("allow-level-read"));

  // When the owner allows it
  fireEvent.click(screen.getByTestId("allow-allow"));

  // Then the invalid page shows and nothing redirects
  expect(await screen.findByTestId("allow-invalid")).toBeTruthy();
  expect(redirects).toEqual([]);
});

test("Given an approval the server refuses When Allow is clicked Then its reason shows and the page stays to choose again", async () => {
  // Given a live request whose server refuses the approval with a reason
  const { redirects } = openAllow({ status: 200, body: REQUEST }, { status: 400, body: { error: "list_work_items cannot be granted yet" } });
  fireEvent.click(await screen.findByTestId("allow-level-read"));

  // When the owner allows it
  fireEvent.click(screen.getByTestId("allow-allow"));

  // Then the reason shows under the page, which still offers Allow
  expect((await screen.findByTestId("allow-problem")).textContent).toBe("list_work_items cannot be granted yet");
  expect(screen.getByTestId("allow-allow")).toBeTruthy();
  expect(redirects).toEqual([]);
});

test("Given a live request When nothing is picked Then Allow is disabled", async () => {
  // Given a live request

  // When the page opens with nothing picked
  openAllow({ status: 200, body: REQUEST });

  // Then Allow cannot be clicked
  expect((await screen.findByTestId<HTMLButtonElement>("allow-allow")).disabled).toBe(true);
});

test("Given no session When a request's page opens Then the token page shows first", async () => {
  // Given a server without a session
  const routes: RouteTable = { "GET /api/session": { status: 401 } };

  // When the request's page opens
  window.location.hash = "#allow/request=r-1";
  render(<App api={createApi(strictFetch(routes))} redirect={() => {}} />);

  // Then the token page shows instead of the Allow page
  expect(await screen.findByTestId("token-card")).toBeTruthy();
  await waitFor(() => expect(screen.queryByTestId("allow-card")).toBeNull());
});

test("Given a request with Read and write picked When the page moves to another request still loading Then it shows no card of the first and starts the second unpicked", async () => {
  // Given request r-1 open with Read and write picked, and request r-2 whose load is held back
  let releaseSecond: (answer: Answer) => void = () => {};
  const posted: string[] = [];
  const routes: RouteTable = {
    "GET /api/session": { status: 204 },
    "GET /api/oauth/requests/r-1": { status: 200, body: REQUEST },
    "GET /api/oauth/requests/r-2": () => new Promise<Answer>((resolve) => (releaseSecond = resolve)),
    "POST /api/oauth/requests/r-1": () => {
      posted.push("r-1");
      return { status: 200, body: { redirect: "http://localhost:53682/callback?code=c-1" } };
    },
    "POST /api/oauth/requests/r-2": () => {
      posted.push("r-2");
      return { status: 200, body: { redirect: "http://localhost:53682/callback?code=c-2" } };
    },
  };
  window.location.hash = "#allow/request=r-1";
  render(<App api={createApi(strictFetch(routes))} redirect={() => {}} />);
  fireEvent.click(await screen.findByTestId("allow-level-write"));

  // When the page moves to r-2
  window.location.hash = "#allow/request=r-2";
  window.dispatchEvent(new HashChangeEvent("hashchange"));

  // Then no card shows while r-2 loads, and once it has loaded nothing is picked
  await waitFor(() => expect(screen.queryByTestId("allow-card")).toBeNull());
  releaseSecond({ status: 200, body: { ...REQUEST, appName: "Other app" } });
  expect((await screen.findByTestId<HTMLButtonElement>("allow-allow")).disabled).toBe(true);
  expect(posted).toEqual([]);
});

test.each(["0", "", "1.5", "366"])("Given 90 days picked When Custom holds %j Then Allow is disabled", async (typed) => {
  // Given a live request with Read picked and 90 days chosen
  openAllow({ status: 200, body: REQUEST });
  fireEvent.click(await screen.findByTestId("allow-level-read"));
  fireEvent.click(screen.getByTestId("allow-expiry-90"));

  // When Custom is chosen and the days box holds a number of days that can't be used
  fireEvent.click(screen.getByTestId("allow-expiry-custom"));
  fireEvent.change(screen.getByTestId("allow-custom-days"), { target: { value: typed } });

  // Then Allow cannot be clicked
  expect(screen.getByTestId<HTMLButtonElement>("allow-allow").disabled).toBe(true);
});

test("Given 90 days picked When Custom holds 120 and Allow is clicked Then 120 days are posted", async () => {
  // Given a live request with Read picked and 90 days chosen
  const { posted } = openAllow({ status: 200, body: REQUEST });
  fireEvent.click(await screen.findByTestId("allow-level-read"));
  fireEvent.click(screen.getByTestId("allow-expiry-90"));

  // When Custom holds 120 and the owner allows
  fireEvent.click(screen.getByTestId("allow-expiry-custom"));
  fireEvent.change(screen.getByTestId("allow-custom-days"), { target: { value: "120" } });
  fireEvent.click(screen.getByTestId("allow-allow"));

  // Then the posted expiry is 120 days
  await screen.findByTestId("allow-allowed");
  expect(posted).toEqual([expect.objectContaining({ days: 120 })]);
});

test("Given Custom holding 0 When Custom is clicked again Then Allow stays disabled", async () => {
  // Given a live request with Read picked, 90 days chosen, then Custom holding 0
  openAllow({ status: 200, body: REQUEST });
  fireEvent.click(await screen.findByTestId("allow-level-read"));
  fireEvent.click(screen.getByTestId("allow-expiry-90"));
  fireEvent.click(screen.getByTestId("allow-expiry-custom"));
  fireEvent.change(screen.getByTestId("allow-custom-days"), { target: { value: "0" } });

  // When Custom is clicked again
  fireEvent.click(screen.getByTestId("allow-expiry-custom"));

  // Then the box still holds 0 and Allow cannot be clicked
  expect(screen.getByTestId<HTMLInputElement>("allow-custom-days").value).toBe("0");
  expect(screen.getByTestId<HTMLButtonElement>("allow-allow").disabled).toBe(true);
});

test.each<[string, Answer]>([
  ["the network is down", "network down"],
  ["the server answers 500", { status: 500 }],
])("Given a request whose load fails because %s When the page opens Then it says the factory could not be reached", async (_, answer) => {
  // Given a request whose load fails

  // When the page opens
  openAllow(answer);

  // Then it asks to reload instead of showing a card
  expect((await screen.findByRole("alert")).textContent).toBe("The factory could not be reached. Reload to try again.");
  expect(screen.queryByTestId("allow-card")).toBeNull();
});

test("Given a request the server does not know When the page opens Then the invalid page shows", async () => {
  // Given a request answered with 404

  // When the page opens
  openAllow({ status: 404 });

  // Then it shows that the request can't be used
  expect(await screen.findByTestId("allow-invalid")).toBeTruthy();
});

test.each<[string, Answer, string]>([
  ["the network is down", "network down", "The factory could not be reached. Try again."],
  ["the server answers 500", { status: 500 }, "The factory could not be reached. Try again."],
  ["the server refuses without a reason", { status: 400 }, "The factory refused the answer."],
])("Given an answer that fails because %s When Allow is clicked Then the page says %j and stays", async (_, answer, problem) => {
  // Given a live request whose answer fails
  const { redirects } = openAllow({ status: 200, body: REQUEST }, answer);
  fireEvent.click(await screen.findByTestId("allow-level-read"));

  // When the owner allows it
  fireEvent.click(screen.getByTestId("allow-allow"));

  // Then the problem shows, Allow can be clicked again and nothing redirects
  expect((await screen.findByTestId("allow-problem")).textContent).toBe(problem);
  await waitFor(() => expect(screen.getByTestId<HTMLButtonElement>("allow-allow").disabled).toBe(false));
  expect(redirects).toEqual([]);
});

test("Given an Allow on r-1 still sending When the page moves to r-2 and r-1's answer then comes Then the browser is not sent to r-1's redirect", async () => {
  // Given request r-1 allowed with Read only, its answer held back
  let releaseFirst: (answer: Answer) => void = () => {};
  const redirects: string[] = [];
  const routes: RouteTable = {
    "GET /api/session": { status: 204 },
    "GET /api/oauth/requests/r-1": { status: 200, body: REQUEST },
    "GET /api/oauth/requests/r-2": { status: 200, body: { ...REQUEST, appName: "Other app" } },
    "POST /api/oauth/requests/r-1": () => new Promise<Answer>((resolve) => (releaseFirst = resolve)),
  };
  const api = createApi(strictFetch(routes));
  const answers: Promise<unknown>[] = [];
  const answerOAuthRequest = api.answerOAuthRequest.bind(api);
  api.answerOAuthRequest = (id, answer) => {
    const result = answerOAuthRequest(id, answer);
    answers.push(result);
    return result;
  };
  window.location.hash = "#allow/request=r-1";
  render(<App api={api} redirect={(url) => redirects.push(url)} />);
  fireEvent.click(await screen.findByTestId("allow-level-read"));
  fireEvent.click(screen.getByTestId("allow-allow"));
  await waitFor(() => expect(answers).toHaveLength(1));

  // When the page moves to r-2 and then r-1's answer arrives
  window.location.hash = "#allow/request=r-2";
  window.dispatchEvent(new HashChangeEvent("hashchange"));
  await screen.findByText("Authorize Other app");
  releaseFirst({ status: 200, body: { redirect: "http://localhost:53682/callback?code=c-1" } });
  await act(async () => {
    await answers[0];
  });

  // Then the browser stays on r-2's page
  expect(redirects).toEqual([]);
  expect(screen.getByText("Authorize Other app")).toBeTruthy();
});

test("Given a session the server no longer accepts When the request is loaded Then the token page shows", async () => {
  // Given a request whose load is answered 401

  // When the page opens
  openAllow({ status: 401 });

  // Then the owner is sent to sign in again instead of being told the factory could not be reached
  expect(await screen.findByTestId("token-card")).toBeTruthy();
  expect(screen.queryByRole("alert")).toBeNull();
});

test("Given a session the server no longer accepts When Allow is clicked Then the token page shows and the browser stays", async () => {
  // Given a live request whose answer is refused with 401
  const { redirects } = openAllow({ status: 200, body: REQUEST }, { status: 401 });
  fireEvent.click(await screen.findByTestId("allow-level-read"));

  // When the owner allows it
  fireEvent.click(screen.getByTestId("allow-allow"));

  // Then the owner is sent to sign in again and nothing redirects
  expect(await screen.findByTestId("token-card")).toBeTruthy();
  expect(screen.queryByTestId("allow-card")).toBeNull();
  expect(redirects).toEqual([]);
});

test("Given a session the server no longer accepts When Deny is clicked Then the token page shows", async () => {
  // Given a live request whose answer is refused with 401
  openAllow({ status: 200, body: REQUEST }, { status: 401 });

  // When the owner denies it
  fireEvent.click(await screen.findByTestId("allow-deny"));

  // Then the owner is sent to sign in again
  expect(await screen.findByTestId("token-card")).toBeTruthy();
});
