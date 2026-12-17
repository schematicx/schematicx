import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { FULL, mount, setupMap } from "./FactoryMapPage.testkit";

setupMap();

describe("START marker", () => {
  it("Given the full factory's map where only Triage starts work When the map renders Then Triage has a START marker and Build has none", async () => {
    // Given
    const served = FULL;

    // When
    await mount(served);

    // Then
    expect(screen.getByTestId("start-triage").textContent).toBe("START");
    expect(document.querySelectorAll("[data-testid^='start-']").length).toBe(1);
  });
});
