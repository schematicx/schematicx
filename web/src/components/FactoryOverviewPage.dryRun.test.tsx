import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { addStation } from "../lib/draftMap";
import { draftProblems } from "../lib/draftProblems";
import { files, mountEditable, setupEditable, setupOverview } from "./FactoryOverviewPage.testkit";

setupOverview();

describe("Factory overview edit mode", () => {
  setupEditable();

  describe("engine dry-run problems", () => {
    const EDITS = "/api/factories/core/edits";
    const plain = (status: number, body: unknown) => Promise.resolve({ ok: status < 300, status, json: () => Promise.resolve(body) } as Response);
    const engineFetcher = (dryRun: () => Promise<Response>) =>
      vi.fn((url: string) => (url === EDITS ? dryRun() : plain(200, files()))) as unknown as typeof fetch;
    const answer = (problems: unknown[]) => () => plain(200, { key: "core", problems });
    // A fault as Go's loader names it: its file, its station when it is in a station's file, and the front-matter key.
    const fault = (station: string | null, key: string, message: string) => ({
      file: station === null ? "factories/core/factory.md" : `factories/core/stations/${station}.md`,
      ...(station === null ? {} : { station }),
      key,
      message,
    });
    const editCalls = (fetcher: typeof fetch) => (fetcher as unknown as ReturnType<typeof vi.fn>).mock.calls.filter(([url]) => url === EDITS);
    const slow = { timeout: 3000 };
    const addedLocal = () => draftProblems(addStation(files(), "core"), "core");

    afterEach(() => vi.useRealTimers());

    it("Given a dry-run problem the local checks lack When editing pauses Then the problems menu lists it", async () => {
      // Given
      window.location.hash = "#overview/factory=core/edit/draft=add";
      const extra = fault("build", "engine-only", "only the engine sees this");
      mountEditable(engineFetcher(answer([extra])));

      // When
      await waitFor(() => expect(screen.getByTestId("fe-problems").textContent).toBe("2 errors ⌄"), slow);
      fireEvent.click(screen.getByTestId("fe-problems"));

      // Then
      expect(screen.getByTestId("fe-problems-menu").textContent).toContain("engine-only: only the engine sees this");
      expect(screen.getByTestId("fe-badge-build").className).toContain("error");
    });

    const factoryWide = fault(null, "engine-factory", "factory-wide");
    const problemRow = (rule: string) => screen.getAllByTestId(/^fe-problem-\d+$/).find((row) => row.textContent.includes(`${rule}:`))!;

    it("Given a dry-run problem of the whole factory When the problems menu is opened Then its row names factory as the place", async () => {
      // Given
      window.location.hash = "#overview/factory=core/edit/draft=add";
      mountEditable(engineFetcher(answer([factoryWide])));
      await waitFor(() => expect(screen.getByTestId("fe-problems").textContent).toBe("2 errors ⌄"), slow);

      // When
      fireEvent.click(screen.getByTestId("fe-problems"));

      // Then
      const row = problemRow("engine-factory");
      expect(row.querySelector(".fe-pn")!.textContent).toBe("factory");
      expect(row.textContent).toContain("engine-factory: factory-wide");
    });

    it("Given the problems menu open with a problem of the whole factory When its row is clicked Then the menu closes and no station is selected", async () => {
      // Given
      window.location.hash = "#overview/factory=core/edit/draft=add";
      mountEditable(engineFetcher(answer([factoryWide])));
      await waitFor(() => expect(screen.getByTestId("fe-problems").textContent).toBe("2 errors ⌄"), slow);
      fireEvent.click(screen.getByTestId("fe-problems"));

      // When
      fireEvent.click(problemRow("engine-factory"));

      // Then
      expect(screen.queryByTestId("fe-problems-menu")).toBeNull();
      expect(screen.queryByTestId("fe-properties")).toBeNull();
      expect(window.location.hash).not.toContain("station=");
    });

    it("Given the problems menu open with a factory problem and a build problem When the build row is clicked Then build is selected", async () => {
      // Given
      window.location.hash = "#overview/factory=core/edit/draft=add";
      const atBuild = fault("build", "engine-only", "only the engine sees this");
      mountEditable(engineFetcher(answer([factoryWide, atBuild])));
      await waitFor(() => expect(screen.getByTestId("fe-problems").textContent).toBe("3 errors ⌄"), slow);
      fireEvent.click(screen.getByTestId("fe-problems"));

      // When
      fireEvent.click(problemRow("engine-only"));

      // Then
      expect(screen.getByTestId("fe-path").textContent).toBe("factories/core/stations/build.md");
      expect(window.location.hash).toContain("station=build");
      expect(screen.queryByTestId("fe-problems-menu")).toBeNull();
    });

    it("Given a dry-run response repeating a local problem under its key When it arrives Then that problem is listed once", async () => {
      // Given
      window.location.hash = "#overview/factory=core/edit/draft=add";
      const [first] = addedLocal();
      const extra = fault("build", "engine-only", "m");
      mountEditable(engineFetcher(answer([fault(first!.station, first!.key!, first!.message), extra])));

      // When
      await waitFor(() => expect(screen.getByTestId("fe-problems").textContent).toBe("2 errors ⌄"), slow);
      fireEvent.click(screen.getByTestId("fe-problems"));

      // Then
      const rows = screen.getAllByTestId(/^fe-problem-/).filter((row) => row.textContent.includes(first!.message));
      expect(rows).toHaveLength(1);
    });

    it("Given a failing dry-run call When editing pauses Then the local problems stay and the note shows in the menu", async () => {
      // Given
      window.location.hash = "#overview/factory=core/edit/draft=add";
      const fetcher = engineFetcher(() => plain(500, {}));
      mountEditable(fetcher);

      // When
      fireEvent.click(await screen.findByTestId("fe-problems"));
      await waitFor(() => expect(editCalls(fetcher)).toHaveLength(1), slow);

      // Then
      await waitFor(() => expect(screen.getByTestId("fe-engine-note").textContent).toBe("The engine check did not run"), slow);
      expect(screen.getByTestId("fe-problems").textContent).toBe("1 error ⌄");
      expect(screen.getByTestId("fe-problem-0")).toBeTruthy();
    });

    it("Given a failing dry-run call and no local problems When editing pauses Then a visible note shows without a problems button", async () => {
      // Given
      const fetcher = engineFetcher(() => Promise.reject(new Error("offline")));
      mountEditable(fetcher);
      fireEvent.click(screen.getByTestId("edit-floor"));
      fireEvent.click(screen.getByTestId("station-review"));
      await screen.findByTestId("fe-properties");

      // When
      fireEvent.change(screen.getByTestId("fe-time_limit"), { target: { value: "45m" } });

      // Then
      await waitFor(() => expect(screen.getByTestId("fe-engine-note").textContent).toBe("The engine check did not run"), slow);
      expect(screen.queryByTestId("fe-problems")).toBeNull();
    });

    it("Given an edited draft When editing has not paused for 600 ms Then no dry-run call is made until it has", async () => {
      // Given
      vi.useFakeTimers();
      window.location.hash = "#overview/factory=core/edit/draft=add";
      const fetcher = engineFetcher(answer([]));
      mountEditable(fetcher);
      await act(() => vi.advanceTimersByTimeAsync(0));

      // When
      await act(() => vi.advanceTimersByTimeAsync(599));

      // Then
      expect(editCalls(fetcher)).toHaveLength(0);
      await act(() => vi.advanceTimersByTimeAsync(1));
      expect(editCalls(fetcher)).toHaveLength(1);
    });

    it("Given a pending pause When the draft changes again Then the earlier pause is dropped and one call follows the last edit", async () => {
      // Given
      vi.useFakeTimers();
      window.location.hash = "#overview/factory=core/edit/draft=add";
      const fetcher = engineFetcher(answer([]));
      mountEditable(fetcher);
      await act(() => vi.advanceTimersByTimeAsync(400));

      // When
      fireEvent.click(screen.getByTestId("fe-add"));
      await act(() => vi.advanceTimersByTimeAsync(400));
      expect(editCalls(fetcher)).toHaveLength(0);
      await act(() => vi.advanceTimersByTimeAsync(200));

      // Then
      expect(editCalls(fetcher)).toHaveLength(1);
    });

    const heldDryRuns = () => {
      const requests: { resolve: (r: Response | PromiseLike<Response>) => void; reject: (e: Error) => void }[] = [];
      const dryRun = () => new Promise<Response>((resolve, reject) => requests.push({ resolve, reject }));
      return { requests, dryRun };
    };
    const stale = fault("build", "stale-only", "from an older draft");
    const flush = () => act(() => vi.advanceTimersByTimeAsync(0));

    it("Given a dry run in flight When the draft changes and the old answer arrives after the new one Then its problem is not shown", async () => {
      // Given
      vi.useFakeTimers();
      window.location.hash = "#overview/factory=core/edit/draft=add";
      const { requests, dryRun } = heldDryRuns();
      mountEditable(engineFetcher(dryRun));
      await flush();
      await act(() => vi.advanceTimersByTimeAsync(600));

      // When
      fireEvent.click(screen.getByTestId("fe-add"));
      await act(() => vi.advanceTimersByTimeAsync(600));
      requests[1]!.resolve(answer([])());
      await flush();
      requests[0]!.resolve(answer([stale])());
      await flush();

      // Then
      fireEvent.click(screen.getByTestId("fe-problems"));
      expect(screen.getByTestId("fe-problems-menu").textContent).not.toContain("stale-only");
      expect(screen.queryByTestId("fe-badge-build")?.className ?? "").not.toContain("warn");
    });

    it("Given a dry run in flight When the draft changes and the old call fails after the new one answers Then no engine note shows", async () => {
      // Given
      vi.useFakeTimers();
      window.location.hash = "#overview/factory=core/edit/draft=add";
      const { requests, dryRun } = heldDryRuns();
      mountEditable(engineFetcher(dryRun));
      await flush();
      await act(() => vi.advanceTimersByTimeAsync(600));

      // When
      fireEvent.click(screen.getByTestId("fe-add"));
      await act(() => vi.advanceTimersByTimeAsync(600));
      requests[1]!.resolve(answer([])());
      await flush();
      requests[0]!.reject(new Error("offline"));
      await flush();

      // Then
      fireEvent.click(screen.getByTestId("fe-problems"));
      expect(screen.getByTestId("fe-problems-menu")).toBeTruthy();
      expect(screen.queryByTestId("fe-engine-note")).toBeNull();
    });

    it("Given a dry run in flight When edit mode is left, the old answer arrives and editing starts again Then its problem is not shown", async () => {
      // Given
      vi.useFakeTimers();
      window.location.hash = "#overview/factory=core/edit/draft=add";
      const { requests, dryRun } = heldDryRuns();
      mountEditable(engineFetcher(dryRun));
      await flush();
      await act(() => vi.advanceTimersByTimeAsync(600));

      // When
      fireEvent.click(screen.getByTestId("fe-done"));
      requests[0]!.resolve(answer([stale])());
      await flush();
      fireEvent.click(screen.getByTestId("edit-floor"));
      await flush();

      // Then
      fireEvent.click(screen.getByTestId("fe-problems"));
      expect(screen.getByTestId("fe-problems-menu").textContent).not.toContain("stale-only");
    });
  });
});
