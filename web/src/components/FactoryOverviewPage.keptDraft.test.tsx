import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { stationFiles } from "../fixtures/oldDefinitions";
import { updatePrompt, updateStation } from "../lib/draftMap";
import { writeKeptDraft } from "../lib/draftStore";
import { FactoryOverviewPage } from "./FactoryOverviewPage";
import { apiOf, files, mountEditable, respond, setupEditable, setupOverview, worldSnapshot } from "./FactoryOverviewPage.testkit";

setupOverview();

describe("Factory overview edit mode", () => {
  setupEditable();

  describe("Kept draft", () => {
    const EDITED_PROMPT = "Size the issue twice before picking the route.\n";
    const keepCoreTriageAt25 = () => {
      const base = files();
      writeKeptDraft("core", { version: 1, base, draft: updateStation(base, "triage", { time_limit: "25m" }), positions: {} });
    };
    const limitField = () => screen.getByTestId("fe-time_limit") as HTMLInputElement;
    const changes = () => screen.getByTestId("fe-changes").textContent;
    const filesFetcher = () => vi.fn((url: string) => respond(url.includes("/minimal/") ? stationFiles("minimal")! : files())) as unknown as typeof fetch;

    it("Given triage's time limit set to 25m and its prompt edited When the page is mounted again at triage's prompt-edit route Then 25m, the edited prompt and 1 station changed show", async () => {
      // Given
      const { unmount } = mountEditable(filesFetcher());
      fireEvent.click(screen.getByTestId("edit-floor"));
      fireEvent.click(screen.getByTestId("station-triage"));
      await screen.findByTestId("fe-properties");
      fireEvent.change(limitField(), { target: { value: "25m" } });
      fireEvent.click(screen.getByTestId("fe-prompt-edit"));
      fireEvent.change(screen.getByTestId("fe-prompt-text"), { target: { value: EDITED_PROMPT } });
      unmount();
      window.location.hash = "#overview/factory=core/edit/station=triage/prompt=edit";

      // When
      mountEditable(filesFetcher());

      // Then
      await waitFor(() => expect(changes()).toBe("1 station changed"));
      expect(limitField().value).toBe("25m");
      expect((screen.getByTestId("fe-prompt-text") as HTMLTextAreaElement).value).toBe(EDITED_PROMPT);
    });

    const upstreamFetcher = () => {
      let upstream = false;
      const fetcher = vi.fn(() => respond(upstream ? updatePrompt(files(), "triage", EDITED_PROMPT) : files())) as unknown as typeof fetch;
      return { fetcher, changeUpstream: () => (upstream = true) };
    };

    it("Given an untouched draft left by Done editing and triage's prompt changed upstream When Edit floor is clicked again Then 0 stations changed shows", async () => {
      // Given
      const { fetcher, changeUpstream } = upstreamFetcher();
      mountEditable(fetcher);
      fireEvent.click(screen.getByTestId("edit-floor"));
      await waitFor(() => expect(changes()).toBe("0 stations changed"));
      fireEvent.click(screen.getByTestId("crumb-floor"));
      changeUpstream();

      // When
      fireEvent.click(screen.getByTestId("edit-floor"));

      // Then
      await waitFor(() => expect((fetcher as unknown as ReturnType<typeof vi.fn>).mock.calls.length).toBeGreaterThanOrEqual(2));
      await waitFor(() => expect(changes()).toBe("0 stations changed"));
      expect(screen.queryByTestId("fe-draft-dropped")).toBeNull();
    });

    it("Given a changed draft left by Done editing and triage's prompt changed upstream When Edit floor is clicked again Then the draft is dropped with its note", async () => {
      // Given
      const { fetcher, changeUpstream } = upstreamFetcher();
      mountEditable(fetcher);
      fireEvent.click(screen.getByTestId("edit-floor"));
      fireEvent.click(screen.getByTestId("station-triage"));
      await screen.findByTestId("fe-properties");
      fireEvent.change(limitField(), { target: { value: "25m" } });
      fireEvent.click(screen.getByTestId("crumb-floor"));
      changeUpstream();

      // When
      fireEvent.click(screen.getByTestId("edit-floor"));

      // Then
      await screen.findByTestId("fe-draft-dropped");
      expect(changes()).toBe("0 stations changed");
    });

    it("Given a changed draft left by Done editing When Edit floor is clicked again and the files are still loading Then Open pull request is disabled", async () => {
      // Given
      let hold = false;
      const fetcher = vi.fn(() => (hold ? new Promise<Response>(() => {}) : respond(files()))) as unknown as typeof fetch;
      mountEditable(fetcher);
      fireEvent.click(screen.getByTestId("edit-floor"));
      fireEvent.click(screen.getByTestId("station-triage"));
      await screen.findByTestId("fe-properties");
      fireEvent.change(limitField(), { target: { value: "25m" } });
      await waitFor(() => expect((screen.getByTestId("fe-open-pr") as HTMLButtonElement).disabled).toBe(false));
      fireEvent.click(screen.getByTestId("crumb-floor"));
      hold = true;

      // When
      fireEvent.click(screen.getByTestId("edit-floor"));

      // Then
      expect((screen.getByTestId("fe-open-pr") as HTMLButtonElement).disabled).toBe(true);
    });

    it("Given a kept draft for core and the read-only floor When Edit floor is clicked Then the kept edit shows and is counted", async () => {
      // Given
      keepCoreTriageAt25();
      window.location.hash = "#overview/factory=core";
      mountEditable(filesFetcher());

      // When
      fireEvent.click(screen.getByTestId("edit-floor"));

      // Then
      await waitFor(() => expect(changes()).toBe("1 station changed"));
      fireEvent.click(screen.getByTestId("station-triage"));
      expect(limitField().value).toBe("25m");
    });

    it("Given a kept draft with its only change When that change is undone Then no kept entry is left for core", async () => {
      // Given
      keepCoreTriageAt25();
      window.location.hash = "#overview/factory=core/edit/station=triage";
      mountEditable(filesFetcher());
      await waitFor(() => expect(changes()).toBe("1 station changed"));

      // When
      fireEvent.change(limitField(), { target: { value: "10m" } });

      // Then
      expect(changes()).toBe("0 stations changed");
      expect(localStorage.getItem("factoryDraft.core")).toBeNull();
    });

    it("Given kept drafts for core and minimal When core's change is undone Then minimal's kept draft is still restored when its edit mode opens", async () => {
      // Given
      keepCoreTriageAt25();
      const minimal = stationFiles("minimal")!;
      writeKeptDraft("minimal", { version: 1, base: minimal, draft: updatePrompt(minimal, "build", EDITED_PROMPT), positions: {} });
      window.location.hash = "#overview/factory=core/edit/station=triage";
      const { unmount } = mountEditable(filesFetcher());
      await waitFor(() => expect(changes()).toBe("1 station changed"));
      fireEvent.change(limitField(), { target: { value: "10m" } });
      unmount();
      window.location.hash = "#overview/factory=minimal/edit/station=build/prompt=edit";

      // When
      render(
        <FactoryOverviewPage snapshot={worldSnapshot(["overview"], "minimal")} onSelect={vi.fn()} factoryKey="minimal" factoryName="Minimal" api={apiOf(filesFetcher())} />,
      );

      // Then
      await waitFor(() => expect(changes()).toBe("1 station changed"));
      expect((screen.getByTestId("fe-prompt-text") as HTMLTextAreaElement).value).toBe(EDITED_PROMPT);
    });

    it("Given a kept value for core that is not JSON When edit mode opens Then the draft is fresh with 0 stations changed", async () => {
      // Given
      localStorage.setItem("factoryDraft.core", "{not json");
      window.location.hash = "#overview/factory=core/edit";

      // When
      mountEditable(filesFetcher());

      // Then
      await waitFor(() => expect((screen.getByTestId("fe-add") as HTMLButtonElement).disabled).toBe(false));
      expect(changes()).toBe("0 stations changed");
    });

    it("Given a kept draft for core and the hash /edit/draft=add When edit mode opens Then the kept edit shows plus one added station", async () => {
      // Given
      keepCoreTriageAt25();
      window.location.hash = "#overview/factory=core/edit/draft=add";

      // When
      mountEditable(filesFetcher());

      // Then
      await waitFor(() => expect(changes()).toBe("2 stations changed"));
      expect(screen.getByTestId("station-station-1")).toBeTruthy();
      fireEvent.click(screen.getByTestId("station-triage"));
      expect(limitField().value).toBe("25m");
    });

    describe("Discard changes", () => {
      const discardButton = () => screen.getByTestId("fe-discard") as HTMLButtonElement;
      const editTriageAt25 = async () => {
        keepCoreTriageAt25();
        const seeded = localStorage.getItem("factoryDraft.core");
        window.location.hash = "#overview/factory=core/edit/station=triage";
        mountEditable(filesFetcher());
        await waitFor(() => expect(changes()).toBe("1 station changed"));
        // The page stores the kept draft again in its own shape; wait for that write so later reads see a settled value.
        await waitFor(() => expect(localStorage.getItem("factoryDraft.core")).not.toBe(seeded));
      };

      it("Given edit mode with 0 stations changed When the edit toolbar shows Then Discard changes is disabled", async () => {
        // Given
        window.location.hash = "#overview/factory=core/edit";

        // When
        mountEditable(filesFetcher());

        // Then
        await waitFor(() => expect((screen.getByTestId("fe-add") as HTMLButtonElement).disabled).toBe(false));
        expect(changes()).toBe("0 stations changed");
        expect(discardButton().disabled).toBe(true);
      });

      it("Given triage's time limit changed to 25m When Discard changes is clicked Then it asks to confirm with Discard and Keep editing", async () => {
        // Given
        await editTriageAt25();

        // When
        fireEvent.click(discardButton());

        // Then
        expect(screen.getByTestId("fe-discard-ask").textContent).toContain("Discard all unsaved changes?");
        expect(screen.getByTestId("fe-discard-confirm").textContent).toBe("Discard");
        expect(screen.getByTestId("fe-discard-cancel").textContent).toBe("Keep editing");
        expect(screen.queryByTestId("fe-discard")).toBeNull();
      });

      it("Given triage's time limit changed to 25m When Discard changes is confirmed Then 0 stations changed shows, triage's limit is back to 10m and no kept entry is left", async () => {
        // Given
        await editTriageAt25();
        fireEvent.click(discardButton());

        // When
        fireEvent.click(screen.getByTestId("fe-discard-confirm"));

        // Then
        expect(changes()).toBe("0 stations changed");
        expect(limitField().value).toBe("10m");
        expect(localStorage.getItem("factoryDraft.core")).toBeNull();
      });

      it("Given triage's time limit changed to 25m When Discard changes is cancelled Then the count, triage's limit and the kept entry are unchanged", async () => {
        // Given
        await editTriageAt25();
        const kept = localStorage.getItem("factoryDraft.core");
        fireEvent.click(discardButton());

        // When
        fireEvent.click(screen.getByTestId("fe-discard-cancel"));

        // Then
        expect(changes()).toBe("1 station changed");
        expect(limitField().value).toBe("25m");
        expect(localStorage.getItem("factoryDraft.core")).toBe(kept);
        expect(screen.queryByTestId("fe-discard-ask")).toBeNull();
      });

      it("Given the discard question open When edit mode is left and entered again Then the question is gone and Discard changes shows", async () => {
        // Given
        await editTriageAt25();
        fireEvent.click(discardButton());

        // When
        fireEvent.click(screen.getByTestId("fe-done"));
        fireEvent.click(screen.getByTestId("edit-floor"));

        // Then
        await waitFor(() => expect(changes()).toBe("1 station changed"));
        expect(screen.queryByTestId("fe-discard-ask")).toBeNull();
        expect(discardButton().disabled).toBe(false);
      });
    });

    describe("on changed floor files", () => {
      const DROPPED = "Your unsaved draft was dropped because the floor changed.";
      const keepStaleCoreDraft = () => {
        const olderBase = updatePrompt(files(), "triage", "An older triage prompt.\n");
        writeKeptDraft("core", { version: 1, base: olderBase, draft: updateStation(olderBase, "triage", { time_limit: "25m" }), positions: {} });
      };

      it("Given a kept core draft whose base differs from the loaded files When edit mode opens Then the draft is fresh, the notice shows and no kept entry is left", async () => {
        // Given
        keepStaleCoreDraft();
        window.location.hash = "#overview/factory=core/edit";

        // When
        mountEditable(filesFetcher());

        // Then
        const notice = await screen.findByTestId("fe-draft-dropped");
        expect(notice.textContent).toContain(DROPPED);
        expect(changes()).toBe("0 stations changed");
        expect(localStorage.getItem("factoryDraft.core")).toBeNull();
      });

      it("Given a kept core draft whose base matches the loaded files When edit mode opens Then no dropped notice shows and the kept edit shows", async () => {
        // Given
        keepCoreTriageAt25();
        window.location.hash = "#overview/factory=core/edit/station=triage";

        // When
        mountEditable(filesFetcher());

        // Then
        await waitFor(() => expect(changes()).toBe("1 station changed"));
        expect(limitField().value).toBe("25m");
        expect(screen.queryByTestId("fe-draft-dropped")).toBeNull();
      });

      it("Given the dropped notice showing When its dismiss button is clicked Then the notice is gone", async () => {
        // Given
        keepStaleCoreDraft();
        window.location.hash = "#overview/factory=core/edit";
        mountEditable(filesFetcher());
        await screen.findByTestId("fe-draft-dropped");

        // When
        fireEvent.click(screen.getByTestId("fe-draft-dropped-dismiss"));

        // Then
        expect(screen.queryByTestId("fe-draft-dropped")).toBeNull();
      });

      it("Given the dropped notice dismissed When edit mode is left and entered again Then the notice does not show again", async () => {
        // Given
        keepStaleCoreDraft();
        window.location.hash = "#overview/factory=core/edit";
        mountEditable(filesFetcher());
        await screen.findByTestId("fe-draft-dropped");
        fireEvent.click(screen.getByTestId("fe-draft-dropped-dismiss"));

        // When
        fireEvent.click(screen.getByTestId("fe-done"));
        fireEvent.click(screen.getByTestId("edit-floor"));

        // Then
        await waitFor(() => expect((screen.getByTestId("fe-add") as HTMLButtonElement).disabled).toBe(false));
        expect(screen.queryByTestId("fe-draft-dropped")).toBeNull();
      });

      it("Given the dropped notice showing When edit mode is left and entered again Then the notice does not show again", async () => {
        // Given
        keepStaleCoreDraft();
        window.location.hash = "#overview/factory=core/edit";
        mountEditable(filesFetcher());
        await screen.findByTestId("fe-draft-dropped");

        // When
        fireEvent.click(screen.getByTestId("fe-done"));
        fireEvent.click(screen.getByTestId("edit-floor"));

        // Then
        await waitFor(() => expect((screen.getByTestId("fe-add") as HTMLButtonElement).disabled).toBe(false));
        expect(screen.queryByTestId("fe-draft-dropped")).toBeNull();
      });
    });
  });
});
