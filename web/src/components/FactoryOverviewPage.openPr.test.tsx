import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { FactoryOverviewPage } from "./FactoryOverviewPage";
import { apiOf, files, mountEditable, setupEditable, setupOverview, station, worldSnapshot } from "./FactoryOverviewPage.testkit";

setupOverview();

describe("Factory overview edit mode", () => {
  setupEditable();

  describe("Open pull request", () => {
    const EDITS = "/api/factories/core/edits";
    const sentJson = (init?: RequestInit): unknown => JSON.parse(init?.body as string);
    const reply = (status: number, body: unknown) => Promise.resolve({ ok: status < 300, status, json: () => Promise.resolve(body) } as Response);
    const prFetcher = (submit: () => Promise<Response>) =>
      vi.fn((url: string, init?: RequestInit) => {
        if (url !== EDITS) return reply(200, files());
        return (sentJson(init) as { dryRun?: boolean }).dryRun ? reply(200, { key: "core", problems: [] }) : submit();
      }) as unknown as typeof fetch;
    const submitted = (fetcher: typeof fetch) =>
      vi.mocked(fetcher).mock.calls
        .filter(([url, init]) => url === EDITS && !(sentJson(init) as { dryRun?: boolean }).dryRun)
        .map(([, init]) => sentJson(init) as { changes: { path: string; content: string }[]; deletes: string[] });
    const editReview = async (fetcher: typeof fetch) => {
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
      const fetcher = vi.fn((url: string, init?: RequestInit) => {
        if (init?.method === "PUT") return reply(500, {});
        if (url !== EDITS) return reply(200, files());
        return (sentJson(init) as { dryRun?: boolean }).dryRun ? reply(200, { key: "core", problems: [] }) : reply(201, created);
      }) as unknown as typeof fetch;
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
      answer({ ok: false, status: 500, json: () => Promise.resolve({ error: "down" }) } as Response);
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
      vi.fn((url: string) => {
        if (url !== EDITS) return reply(200, { ...files(), saveBy: "folder" });
        return reply(200, { key: "core", problems: [] });
      }) as unknown as typeof fetch;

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
