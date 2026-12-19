import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { updateStation } from "../lib/draftMap";
import type { StationFiles } from "../issueTypes";
import { files, mount, mountEditable, respond, setupEditable, setupOverview, station, worldSnapshot } from "./FactoryOverviewPage.testkit";

setupOverview();

describe("START marker", () => {
  setupEditable();

  it("Given core's map where only Triage starts work When the map renders Then Triage has a START marker and Build has none", () => {
    // Given
    const served = worldSnapshot(["overview"]);

    // When
    mount(served);

    // Then
    expect(screen.getByTestId("start-triage").textContent).toBe("START");
    expect(screen.queryByTestId("start-build")).toBeNull();
  });

  it("Given the core draft in edit mode When triage's last trigger is removed and build gets a manual trigger Then the START marker moves to build", async () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    fireEvent.click(screen.getByTestId("edit-floor"));
    await waitFor(() => expect(station("spec_review").textContent).toContain("waits for pr_merged"));

    // When
    fireEvent.click(station("triage"));
    fireEvent.click(screen.getByTestId("fe-trigger-remove-1"));
    fireEvent.click(screen.getByTestId("fe-trigger-remove-0"));
    fireEvent.click(station("build"));
    fireEvent.click(screen.getByTestId("fe-add-manual"));

    // Then
    expect(screen.queryByTestId("start-triage")).toBeNull();
    expect(screen.getByTestId("start-build")).toBeTruthy();
  });
});

describe("label used twice", () => {
  setupEditable();

  const withBuildOnTriageLabel = (): StationFiles => updateStation(files(), "build", { starts_on: { label: "factory:triage" } });
  const loadedEdit = async (served: StationFiles) => {
    mountEditable(vi.fn(() => respond(served)) as unknown as typeof fetch);
    fireEvent.click(screen.getByTestId("edit-floor"));
    await waitFor(() => expect(station("spec_review").textContent).toContain("waits for pr_merged"));
  };
  const flagShownOn = (name: string) => {
    fireEvent.click(station(name));
    return screen.queryByTestId("fe-msg-label-factory:triage") !== null;
  };

  it("Given a draft where triage and build both start on factory:triage When each station is opened Then build, the later file, flags the label naming triage", async () => {
    // Given
    await loadedEdit(withBuildOnTriageLabel());

    // When
    const flags = [flagShownOn("triage"), flagShownOn("build")];

    // Then
    expect(flags).toEqual([false, true]);
    expect(screen.getByTestId("fe-label-0-factory:triage").classList.contains("bad")).toBe(true);
    expect(screen.getByTestId("fe-msg-label-factory:triage").textContent).toBe("label factory:triage also starts station triage");
  });

  it("Given a draft where triage and build both start on factory:triage When build's label is renamed to factory:build Then neither station flags it", async () => {
    // Given
    await loadedEdit(withBuildOnTriageLabel());
    fireEvent.click(station("build"));

    // When
    fireEvent.click(screen.getByTestId("fe-label-remove-0-factory:triage"));
    fireEvent.click(screen.getByTestId("fe-add-issue"));
    fireEvent.change(screen.getByTestId("fe-label-add-0"), { target: { value: "factory:build" } });
    fireEvent.keyDown(screen.getByTestId("fe-label-add-0"), { key: "Enter" });

    // Then
    expect(screen.getByTestId("fe-label-0-factory:build")).toBeTruthy();
    expect([flagShownOn("build"), flagShownOn("triage")]).toEqual([false, false]);
  });
});
