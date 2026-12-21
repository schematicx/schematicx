import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi, type Mock } from "vitest";
import type { Fetcher } from "../api";
import { FactoryOverviewPage } from "./FactoryOverviewPage";
import { apiOf, files, mountEditable, setupEditable, setupOverview, station, worldSnapshot } from "./FactoryOverviewPage.testkit";

setupOverview();

describe("Factory overview edit mode", () => {
  setupEditable();

  describe("Open pull request", () => {
    const EDITS = "/api/factories/core/edits";
    const sentJson = (init?: RequestInit): unknown => {
      if (typeof init?.body !== "string") throw new Error("the request has no JSON body");
      return JSON.parse(init.body);
    };
    const isDryRun = (init?: RequestInit) => {
      const sent = sentJson(init);
      return typeof sent === "object" && sent !== null && "dryRun" in sent && sent.dryRun === true;
    };
    const submittedEdit = (init?: RequestInit) => {
      const sent = sentJson(init);
      if (typeof sent !== "object" || sent === null || !("changes" in sent) || !("deletes" in sent) || !Array.isArray(sent.changes) || !Array.isArray(sent.deletes)) throw new Error("the request is not an edit");
      const changes = sent.changes.map((change: unknown) => {
        if (typeof change !== "object" || change === null || !("path" in change) || !("content" in change) || typeof change.path !== "string" || typeof change.content !== "string") throw new Error("the edit has a malformed change");
        return { path: change.path, content: change.content };
      });
      const deletes = sent.deletes.map((path: unknown) => {
        if (typeof path !== "string") throw new Error("the edit has a malformed delete");
        return path;
      });
      return { changes, deletes };
    };
    const reply = (status: number, body: unknown) => Promise.resolve(new Response(JSON.stringify(body), { status }));
    const prFetcher = (submit: () => Promise<Response>) =>
      vi.fn<Fetcher>((url: string, init?: RequestInit) => {
        if (url !== EDITS) return reply(200, files());
        return isDryRun(init) ? reply(200, { key: "core", problems: [] }) : submit();
      });
    const submitted = (fetcher: Mock<Fetcher>) =>
      fetcher.mock.calls
        .filter(([url, init]) => url === EDITS && !isDryRun(init))
        .map(([, init]) => submittedEdit(init));
    const editReview = async (fetcher: Fetcher) => {
      mountEditable(fetcher);
      fireEvent.click(screen.getByTestId("edit-floor"));
      fireEvent.click(screen.getByTestId("station-review"));
      await screen.findByTestId("fe-properties");
      fireEvent.change(screen.getByTestId("fe-time_limit"), { target: { value: "45m" } });
    };
    const openButton = () => screen.getByTestId<HTMLButtonElement>("fe-open-pr");

    it("Given a successful Open pull request When it completes Then edit mode closes and the banner shows the text and link", async () => {
      // Given
      const created = { key: "core", pullRequest: 12, url: "https://github.com/acme/defs/pull/12", problems: [] };
      const fetcher = prFetcher(() => reply(201, created));
      await editReview(fetcher);

      // When
      fireEvent.click(openButton());

      // Then
      await waitFor(() => expect(screen.getByTestId("fe-pending")).toBeTruthy());
      expect(screen.getByTestId("fe-pending").textContent).toContain(
        "Pull request opened with edits to Core. The changes go live after you merge the pull request and promote.",
      );
      expect(screen.getByTestId("fe-pr-link").textContent).toBe("acme/defs#12");
      expect(screen.queryByTestId("fe-done")).toBeNull();
      expect(screen.getByTestId("edit-floor")).toBeTruthy();
    });

    it("Given a card whose position save failed When a pull request is opened Then the read-only map draws the card at its saved spot", async () => {
      // Given
      const created = { key: "core", pullRequest: 12, url: "https://github.com/acme/defs/pull/12", problems: [] };
      const fetcher = vi.fn<Fetcher>((url: string, init?: RequestInit) => {
        if (init?.method === "PUT") return reply(500, {});
        if (url !== EDITS) return reply(200, files());
        return isDryRun(init) ? reply(200, { key: "core", problems: [] }) : reply(201, created);
      });
      await editReview(fetcher);
      const left = station("plan").style.left;
      fireEvent.mouseDown(station("plan"), { button: 0, clientX: 100, clientY: 100 });
      fireEvent.mouseMove(window, { clientX: 160, clientY: 100 });
      fireEvent.mouseUp(window, { clientX: 160, clientY: 100 });
      await screen.findByTestId("fe-position-retry");

      // When
      fireEvent.click(openButton());

      // Then
      await screen.findByTestId("fe-pending");
      await waitFor(() => expect(station("plan").style.left).toBe(left));
    });

    it("Given a pull request opened from an edit When Edit floor is clicked again Then no station is changed and Open pull request is disabled", async () => {
      // Given
      const created = { key: "core", pullRequest: 12, url: "https://github.com/acme/defs/pull/12", problems: [] };
      await editReview(prFetcher(() => reply(201, created)));
      fireEvent.click(openButton());
      await screen.findByTestId("fe-pending");

      // When
      fireEvent.click(screen.getByTestId("edit-floor"));

      // Then
      await waitFor(() => expect(screen.getByTestId("fe-changes").textContent).toBe("0 stations changed"));
      expect(openButton().disabled).toBe(true);
    });

    it("Given a refused Open pull request When it completes Then no banner shows and edit mode stays open", async () => {
      // Given
      const fetcher = prFetcher(() => reply(409, { error: "refused" }));
      await editReview(fetcher);

      // When
      fireEvent.click(openButton());

      // Then
      await waitFor(() => expect(screen.getByTestId("fe-refusal-message")).toBeTruthy());
      expect(screen.queryByTestId("fe-pending")).toBeNull();
      expect(screen.getByTestId("fe-done")).toBeTruthy();
    });

    it("Given Open pull request waiting for the server When the time limit is changed again Then the draft keeps the sent value", async () => {
      // Given
      let answer: (r: Response) => void = () => {};
      const fetcher = prFetcher(() => new Promise<Response>((resolve) => (answer = resolve)));
      await editReview(fetcher);
      fireEvent.click(openButton());
      await waitFor(() => expect(submitted(fetcher)).toHaveLength(1));

      // When
      fireEvent.change(screen.getByTestId("fe-time_limit"), { target: { value: "90m" } });

      // Then
      expect(screen.getByTestId<HTMLInputElement>("fe-time_limit").value).toBe("45m");
      answer(new Response(JSON.stringify({ error: "down" }), { status: 500 }));
      await waitFor(() => expect(openButton().disabled).toBe(false));
    });

    it("Given Open pull request waiting for the server When the Raw tab is shown Then its text cannot be edited", async () => {
      // Given
      const fetcher = prFetcher(() => new Promise<Response>(() => {}));
      await editReview(fetcher);
      fireEvent.click(openButton());
      await waitFor(() => expect(submitted(fetcher)).toHaveLength(1));

      // When
      fireEvent.click(screen.getByTestId("fe-tab-raw"));

      // Then
      expect(screen.getByTestId("fe-raw").matches(":disabled")).toBe(true);
    });

    it("Given one changed station When Open pull request is clicked Then the changed file is sent and the pull request is reported", async () => {
      // Given
      const onOpened = vi.fn();
      const created = { key: "core", pullRequest: 12, url: "https://github.com/acme/defs/pull/12", problems: [] };
      const fetcher = prFetcher(() => reply(201, created));
      render(<FactoryOverviewPage snapshot={worldSnapshot(["overview"])} onSelect={vi.fn()} factoryKey="core" api={apiOf(fetcher)} onOpened={onOpened} />);
      fireEvent.click(screen.getByTestId("edit-floor"));
      fireEvent.click(screen.getByTestId("station-review"));
      await screen.findByTestId("fe-properties");
      fireEvent.change(screen.getByTestId("fe-time_limit"), { target: { value: "45m" } });

      // When
      fireEvent.click(openButton());

      // Then
      await waitFor(() => expect(onOpened).toHaveBeenCalled());
      const [sent] = submitted(fetcher);
      expect(sent!.changes.map((c) => c.path)).toEqual(["factories/core/stations/review.md"]);
      expect(sent!.changes[0]!.content).toContain("time_limit: 45m");
      expect(sent!.deletes).toEqual([]);
      expect(onOpened).toHaveBeenCalledWith("core", 12);
    });

    it("Given a refused submission When Open pull request is clicked Then the message and problems show and the draft is unchanged", async () => {
      // Given
      const problem = { file: "factories/core/stations/review.md", station: "review", key: "bad-limit", message: "too long" };
      const fetcher = prFetcher(() => reply(422, { key: "core", problems: [problem] }));
      await editReview(fetcher);

      // When
      fireEvent.click(openButton());

      // Then
      await waitFor(() => expect(screen.getByTestId("fe-refusal-problem-0").textContent).toContain("bad-limit: too long"));
      expect(screen.getByTestId("fe-refusal-message")).toBeTruthy();
      expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed");
      expect(screen.getByTestId<HTMLInputElement>("fe-time_limit").value).toBe("45m");
      expect(screen.queryByTestId("fe-pending")).toBeNull();
    });

    it("Given a refusal holding a problem of the whole factory When Open pull request is clicked Then its row names factory, the rule and the message", async () => {
      // Given
      const problem = { file: "factories/core/factory.md", key: "bad-factory", message: "whole factory" };
      const fetcher = prFetcher(() => reply(422, { key: "core", problems: [problem] }));
      await editReview(fetcher);

      // When
      fireEvent.click(openButton());

      // Then
      const row = await screen.findByTestId("fe-refusal-problem-0");
      expect(row.querySelector(".fe-pn")!.textContent).toBe("factory");
      expect(row.textContent).toContain("bad-factory: whole factory");
    });

    it("Given a refusal with a message When Open pull request is clicked Then the engine message shows", async () => {
      // Given
      const message = "factory 'core' has an open edit pull request: #7";
      const fetcher = prFetcher(() => reply(409, { error: message }));
      await editReview(fetcher);

      // When
      fireEvent.click(openButton());

      // Then
      await waitFor(() => expect(screen.getByTestId("fe-refusal-message").textContent).toBe(message));
    });

    const folderFetcher = () =>
      vi.fn<Fetcher>((url: string) => {
        if (url !== EDITS) return reply(200, { ...files(), saveBy: "folder" });
        return reply(200, { key: "core", problems: [] });
      });

    it("Given a definition Go saves into its folder When a changed station is saved Then edit mode closes and Saved shows with the station's panel", async () => {
      // Given
      await editReview(folderFetcher());

      // When
      fireEvent.click(screen.getByTestId("fe-save"));

      // Then
      await screen.findByTestId("fe-saved");
      expect([screen.queryByTestId("fe-done"), screen.queryByTestId("fe-pending"), screen.getByTestId("station-panel-edit").textContent]).toEqual([
        null,
        null,
        "✎ Edit this station",
      ]);
    });

    it("Given a definition Go saves into its folder When edit mode opens Then the button says Save and no pull request button shows", async () => {
      // Given
      mountEditable(folderFetcher());

      // When
      fireEvent.click(screen.getByTestId("edit-floor"));

      // Then
      expect((await screen.findByTestId("fe-save")).textContent).toBe("Save");
      expect(screen.queryByTestId("fe-open-pr")).toBeNull();
    });

    it("Given no changes When edit mode opens Then Open pull request is disabled", async () => {
      // Given
      mountEditable(prFetcher(() => reply(201, {})));

      // When
      fireEvent.click(screen.getByTestId("edit-floor"));

      // Then
      await screen.findByTestId("fe-changes");
      expect(openButton().disabled).toBe(true);
    });

    it("Given an untouched draft When Open pull request is clicked Then no edit is submitted and edit mode stays open", async () => {
      // Given
      const fetcher = prFetcher(() => reply(201, {}));
      mountEditable(fetcher);
      fireEvent.click(screen.getByTestId("edit-floor"));
      await waitFor(() => expect(screen.getByTestId<HTMLButtonElement>("fe-add").disabled).toBe(false));

      // When
      fireEvent.click(openButton());

      // Then
      expect(submitted(fetcher)).toHaveLength(0);
      expect(screen.getByTestId("fe-done")).toBeTruthy();
    });

    it("Given one change and no problems When edit mode shows it Then Open pull request is enabled", async () => {
      // Given / When
      await editReview(prFetcher(() => reply(201, {})));

      // Then
      expect(openButton().disabled).toBe(false);
    });

    it("Given an added station with error problems When edit mode shows it Then Open pull request is disabled", async () => {
      // Given
      window.location.hash = "#overview/factory=core/edit/draft=add";

      // When
      mountEditable(prFetcher(() => reply(201, {})));

      // Then
      await screen.findByTestId("fe-problems");
      expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed");
      expect(openButton().disabled).toBe(true);
    });

    it("Given a kept draft with one change When the edit pull request opens successfully Then no kept entry is left for core", async () => {
      // Given
      const created = { key: "core", pullRequest: 12, url: "https://github.com/acme/defs/pull/12", problems: [] };
      await editReview(prFetcher(() => reply(201, created)));
      expect(localStorage.getItem("factoryDraft.core")).not.toBeNull();

      // When
      fireEvent.click(openButton());

      // Then
      await screen.findByTestId("fe-pending");
      expect(localStorage.getItem("factoryDraft.core")).toBeNull();
    });

    it("Given a kept draft with one change When the edit pull request is refused Then the kept entry stays", async () => {
      // Given
      await editReview(prFetcher(() => reply(409, { error: "refused" })));

      // When
      fireEvent.click(openButton());

      // Then
      await screen.findByTestId("fe-refusal-message");
      expect(localStorage.getItem("factoryDraft.core")).not.toBeNull();
    });
  });
});
