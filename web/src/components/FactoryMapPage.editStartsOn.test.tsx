import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { editServer, mountEdit, setupMap } from "./FactoryMapPage.testkit";

setupMap();

const rawOf = () => {
  fireEvent.click(screen.getByTestId("fe-tab-raw"));
  const text = (screen.getByTestId("fe-raw") as HTMLTextAreaElement).value;
  fireEvent.click(screen.getByTestId("fe-tab-properties"));
  return text;
};

describe("starts_on in the edit panel", () => {
  it("Given Triage on label factory:ready When Build is given the same label Then Triage's label is marked bad with the loader's message", async () => {
    // Given Build's panel
    await mountEdit(editServer(), "#overview/factory=full/edit/station=build");

    // When Build starts on factory:ready too, and Triage's panel opens
    fireEvent.change(screen.getByTestId("fe-starts-label"), { target: { value: "factory:ready" } });
    fireEvent.click(screen.getByTestId("station-triage"));

    // Then Triage, the later of the two, flags its label
    expect([screen.getByTestId("fe-starts-label").className, screen.getByTestId("fe-msg-label-factory:ready").textContent]).toEqual([
      "fe-input bad",
      "label factory:ready also starts station build",
    ]);
  });

  it("Given Triage on a label When the label is emptied with no schedule and manual off Then its text has no starts_on key", async () => {
    // Given Triage's panel, with manual switched on and a schedule typed
    await mountEdit(editServer(), "#overview/factory=full/edit/station=triage");
    fireEvent.click(screen.getByTestId("fe-starts-manual"));
    fireEvent.change(screen.getByTestId("fe-starts-schedule"), { target: { value: "@daily" } });

    // When emptying all three
    fireEvent.change(screen.getByTestId("fe-starts-label"), { target: { value: "" } });
    fireEvent.change(screen.getByTestId("fe-starts-schedule"), { target: { value: "" } });
    fireEvent.click(screen.getByTestId("fe-starts-manual"));

    // Then
    expect(rawOf()).toBe("---\nnext: build\n---\nSort the issue.\n");
  });

  it("Given Triage's label emptied When nothing else starts the factory Then the factory's problem shows", async () => {
    // Given Triage's panel
    await mountEdit(editServer(), "#overview/factory=full/edit/station=triage");

    // When emptying its label
    fireEvent.change(screen.getByTestId("fe-starts-label"), { target: { value: "" } });

    // Then
    expect(screen.getByTestId("fe-problems").textContent).toBe("1 problem ⌄");
  });

  it("Given Triage When a schedule and a repo are added and manual switched on Then starts_on holds all of them", async () => {
    // Given Triage's panel
    await mountEdit(editServer(), "#overview/factory=full/edit/station=triage");

    // When filling in the schedule, a repo and manual
    fireEvent.change(screen.getByTestId("fe-starts-schedule"), { target: { value: "0 6 * * 1" } });
    fireEvent.change(screen.getByTestId("fe-starts-repos-add"), { target: { value: "acme/billing" } });
    fireEvent.blur(screen.getByTestId("fe-starts-repos-add"));
    fireEvent.click(screen.getByTestId("fe-starts-manual"));

    // Then
    expect(rawOf()).toBe("---\nstarts_on: { label: factory:ready, schedule: 0 6 * * 1, repos: [acme/billing], manual: true }\nnext: build\n---\nSort the issue.\n");
  });
});
