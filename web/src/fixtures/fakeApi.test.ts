import { describe, expect, it } from "vitest";
import { parseRoute } from "../router";
import type { FactoryLayout } from "../types";
import { fakeApi } from "./fakeApi";

const MOVED: FactoryLayout = { pos: { review: [40, 220] }, lines: {} };

describe("fakeApi factory layout", () => {
  it("Given a layout PUT for Full When the layout is read again Then it answers what was stored", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=full"));
    await api.saveFactoryLayout("full", MOVED);

    // When
    const layout = await api.getFactoryLayout("full");

    // Then
    expect(layout).toEqual(MOVED);
  });

  it("Given Full's moved sample layout is deleted When the layout is read again Then nothing is stored", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=full/edit/layout=moved"));
    await api.resetFactoryLayout("full");

    // When
    const layout = await api.getFactoryLayout("full");

    // Then
    expect(layout).toEqual({ pos: {}, lines: {} });
  });

  it("Given Full's shaped sample When its Merge to Build line is deleted Then later reads hold no shape for that line", async () => {
    // Given
    const api = fakeApi(parseRoute("#overview/factory=full/edit/layout=shaped"));

    // When
    const ok = await api.deleteLayoutLine("full", "merge>build");

    // Then
    expect(ok).toBe(true);
    expect((await api.getFactoryLayout("full"))?.lines).not.toHaveProperty(["merge>build"]);
  });
});
