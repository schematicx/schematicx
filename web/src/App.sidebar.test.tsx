import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { App } from "./App";
import { fakeApi } from "./fixtures/fakeApi";
import { parseRoute } from "./router";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  localStorage.clear();
  window.location.hash = "";
});

// Opens `hash` against the fixtures' server and waits for the sidebar, shown or hidden. The server answers the work
// item of `served`, as it does only for the work item its own route names.
async function mount(hash = "#work-items", served = hash) {
  window.location.hash = hash;
  const view = render(<App api={fakeApi(parseRoute(served))} />);
  await vi.waitFor(() => expect(document.querySelector(".sidebar")).not.toBeNull());
  return view;
}

const sidebar = () => document.querySelector<HTMLElement>(".sidebar")!;

describe("the sidebar's entries", () => {
  const entries = [
    { entry: "nav-overview", hash: "#overview", page: "page-overview" },
    { entry: "nav-issues", hash: "#work-items", page: "page-work-items" },
    { entry: "nav-prs", hash: "#prs", page: "page-prs" },
    { entry: "nav-activity", hash: "#activity", page: "page-activity" },
    { entry: "nav-metrics", hash: "#metrics", page: "page-metrics" },
    { entry: "inbox-tile", hash: "#inbox", page: "page-inbox" },
  ];

  it.each(entries)("Given a work item open When $entry is clicked Then the hash is $hash and $page shows with the entry current", async ({ entry, hash, page }) => {
    // Given
    await mount("#work-item/w-13");
    await screen.findByTestId("page-work-item");

    // When
    fireEvent.click(screen.getByTestId(entry));

    // Then
    expect(await screen.findByTestId(page)).toBeTruthy();
    expect(window.location.hash).toBe(hash);
    expect(screen.getByTestId(entry).getAttribute("aria-current")).toBe("true");
  });

  it("Given the fixtures' work items When the sidebar shows Then the Inbox tile counts those waiting for the person", async () => {
    // When
    await mount("#work-items");

    // Then
    expect((await screen.findByTestId("inbox-tile-count")).textContent).toBe("3");
  });

  it("Given Work items open When a floor's search result is picked Then that factory's map opens", async () => {
    // Given
    await mount("#work-items");
    await screen.findByTestId("page-work-items");
    fireEvent.change(screen.getByTestId("search-input"), { target: { value: "Minimal" } });

    // When
    fireEvent.click(await screen.findByTestId("search-result-floor-minimal"));

    // Then
    expect(await screen.findByTestId("fe-map")).toBeTruthy();
    expect(window.location.hash).toBe("#overview/factory=minimal");
  });

  it("Given Work items open When a work item's search result is picked Then that work item's page opens", async () => {
    // Given
    await mount("#work-items", "#work-item/w-13");
    await screen.findByTestId("page-work-items");
    fireEvent.change(screen.getByTestId("search-input"), { target: { value: "Snap" } });

    // When
    fireEvent.click(await screen.findByTestId("search-result-w-13"));

    // Then
    expect((await screen.findByTestId("crumb-current")).textContent).toBe("#142 Snap guides between frames");
    expect(window.location.hash).toBe("#work-item/w-13");
  });
});

describe("the sidebar layout", () => {
  it("Given the page When it loads Then the sidebar is 304 px wide and the header has no expand button", async () => {
    // When
    await mount();

    // Then
    expect(sidebar().style.width).toBe("304px");
    expect(screen.queryByRole("button", { name: "Expand sidebar" })).toBeNull();
  });

  it("Given a drag When released Then the width is saved, and a reload shows it", async () => {
    // Given
    const first = await mount();
    const handle = screen.getByRole("separator", { name: "Resize sidebar" });

    // When
    fireEvent.mouseDown(handle, { clientX: 304 });
    fireEvent.mouseMove(document, { clientX: 354 });
    fireEvent.mouseUp(document, { clientX: 354 });
    first.unmount();
    await mount();

    // Then
    expect(localStorage.getItem("factorySideW3")).toBe("354");
    expect(sidebar().style.width).toBe("354px");
  });

  it("Given a changed width When double-clicking the handle Then it is 304 and 304 is stored", async () => {
    // Given
    localStorage.setItem("factorySideW3", "400");
    await mount();

    // When
    fireEvent.doubleClick(screen.getByRole("separator", { name: "Resize sidebar" }));

    // Then
    expect(sidebar().style.width).toBe("304px");
    expect(localStorage.getItem("factorySideW3")).toBe("304");
  });

  it("Given a collapsed sidebar When a work item shows Then an Expand button starts the main header", async () => {
    // Given
    localStorage.setItem("factorySideC", "1");

    // When
    await mount("#work-item/w-13");

    // Then
    expect(document.querySelector(".ticket-header")!.firstElementChild).toBe(screen.getByRole("button", { name: "Expand sidebar" }));
  });

  it("Given the sidebar When it loads Then there is no collapse button", async () => {
    // When
    await mount();

    // Then
    expect(screen.queryByRole("button", { name: "Collapse sidebar" })).toBeNull();
  });

  it("Given a collapsed sidebar When reloaded Then it is still hidden, and Expand brings it back and stores that", async () => {
    // Given
    localStorage.setItem("factorySideC", "1");
    await mount();
    expect(sidebar().hidden).toBe(true);

    // When
    fireEvent.click(screen.getByRole("button", { name: "Expand sidebar" }));

    // Then
    expect(sidebar().hidden).toBe(false);
    expect(screen.queryByRole("button", { name: "Expand sidebar" })).toBeNull();
    expect(localStorage.getItem("factorySideC")).toBe("0");
  });

  it("Given a collapsed sidebar and no work items When the page shows Then the page can still be expanded", async () => {
    // Given
    localStorage.setItem("factorySideC", "1");

    // When
    await mount("#work-items/empty");

    // Then
    expect(screen.getByRole("button", { name: "Expand sidebar" })).toBeTruthy();
  });

  describe("on a narrow viewport", () => {
    // The narrow-viewport media query, whose `matches` a test flips with a `change` event as a resized browser does.
    let narrowQuery: EventTarget & { matches: boolean; media: string };
    const viewport = (narrow: boolean) => {
      narrowQuery = Object.assign(new EventTarget(), { matches: narrow, media: "(max-width: 767.98px)", onchange: null });
      vi.spyOn(window, "matchMedia").mockImplementation(
        (media: string) =>
          (media === narrowQuery.media ? narrowQuery : Object.assign(new EventTarget(), { matches: false, media, onchange: null })) as unknown as MediaQueryList,
      );
    };
    const resize = (narrow: boolean) =>
      act(() => {
        narrowQuery.matches = narrow;
        narrowQuery.dispatchEvent(new Event("change"));
      });
    const stored = () => ({ collapsed: localStorage.getItem("factorySideC"), width: localStorage.getItem("factorySideW3") });

    it("Given a narrow viewport When a work item shows Then the sidebar is hidden and an Expand button starts the main header", async () => {
      // Given
      viewport(true);

      // When
      await mount("#work-item/w-13");

      // Then
      expect(sidebar().hidden).toBe(true);
      expect(document.querySelector(".ticket-header")!.firstElementChild).toBe(screen.getByRole("button", { name: "Expand sidebar" }));
    });

    it("Given a narrow viewport When the Pull requests page shows Then the sidebar is hidden and the Expand button shows", async () => {
      // Given
      viewport(true);

      // When
      await mount("#prs");

      // Then
      expect(await screen.findByTestId("page-prs")).toBeTruthy();
      expect(sidebar().hidden).toBe(true);
      expect(screen.getByRole("button", { name: "Expand sidebar" })).toBeTruthy();
    });

    it("Given an open sidebar stored at 400 px When the viewport narrows and widens again Then it is open at 400 px and storage is unchanged", async () => {
      // Given
      localStorage.setItem("factorySideW3", "400");
      viewport(false);
      await mount();
      const before = stored();

      // When
      resize(true);
      const hiddenWhileNarrow = sidebar().hidden;
      resize(false);

      // Then
      expect(hiddenWhileNarrow).toBe(true);
      expect(sidebar().hidden).toBe(false);
      expect(sidebar().style.width).toBe("400px");
      expect(screen.queryByRole("button", { name: "Expand sidebar" })).toBeNull();
      expect(stored()).toEqual(before);
      expect(before).toEqual({ collapsed: null, width: "400" });
    });

    it("Given a collapsed sidebar on a narrow viewport When the viewport widens Then the sidebar stays collapsed with the Expand button", async () => {
      // Given
      localStorage.setItem("factorySideC", "1");
      viewport(true);
      await mount();

      // When
      resize(false);

      // Then
      expect(sidebar().hidden).toBe(true);
      expect(screen.getByRole("button", { name: "Expand sidebar" })).toBeTruthy();
      expect(localStorage.getItem("factorySideC")).toBe("1");
    });

    it("Given a stored layout When the viewport narrows, Expand is clicked and it widens again Then neither factorySideC nor factorySideW3 is written", async () => {
      // Given
      localStorage.setItem("factorySideW3", "400");
      viewport(false);
      await mount();
      const setItem = vi.spyOn(Storage.prototype, "setItem");

      // When
      resize(true);
      fireEvent.click(screen.getByRole("button", { name: "Expand sidebar" }));
      resize(false);

      // Then
      expect(setItem.mock.calls.filter(([key]) => key === "factorySideC" || key === "factorySideW3")).toEqual([]);
      expect(stored()).toEqual({ collapsed: null, width: "400" });
    });

    describe("the drawer", () => {
      const expandButton = () => screen.getByRole("button", { name: "Expand sidebar" });
      const scrim = () => document.querySelector<HTMLElement>(".sidebar-scrim");
      const drawerShown = () => !sidebar().hidden && sidebar().classList.contains("drawer");
      const openDrawer = async () => {
        viewport(true);
        await mount("#work-items", "#work-item/w-11");
        await screen.findByTestId("page-work-items");
        fireEvent.click(expandButton());
      };

      it("Given a narrow viewport and a work item When Expand is clicked Then the sidebar shows as a drawer over a scrim", async () => {
        // Given
        viewport(true);
        await mount("#work-item/w-13");

        // When
        fireEvent.click(expandButton());

        // Then
        expect(drawerShown()).toBe(true);
        expect(scrim()).not.toBeNull();
      });

      it("Given a narrow viewport and a work item When Expand is clicked Then focus moves to the drawer's search field", async () => {
        // Given
        viewport(true);
        await mount("#work-item/w-13");

        // When
        fireEvent.click(expandButton());

        // Then
        expect(document.activeElement).toBe(screen.getByTestId("search-input"));
      });

      it("Given a narrow viewport and a work item When Expand is clicked Then the page behind the scrim is inert", async () => {
        // Given
        viewport(true);
        await mount("#work-item/w-13");

        // When
        fireEvent.click(expandButton());

        // Then
        expect(document.querySelector("main")!.hasAttribute("inert")).toBe(true);
      });

      it("Given the drawer open When the scrim is clicked Then the page is no longer inert", async () => {
        // Given
        await openDrawer();

        // When
        fireEvent.click(scrim()!);

        // Then
        expect(document.querySelector("main")!.hasAttribute("inert")).toBe(false);
      });

      it("Given the drawer open When it is shown Then it has no resize handle", async () => {
        // Given
        await openDrawer();

        // When
        const handle = screen.queryByRole("separator", { name: "Resize sidebar" });

        // Then
        expect(handle).toBeNull();
      });

      it("Given the drawer open When a work item's search result is picked Then the drawer closes and that work item shows", async () => {
        // Given
        await openDrawer();
        fireEvent.change(screen.getByTestId("search-input"), { target: { value: "Prorate" } });

        // When
        fireEvent.click(screen.getByTestId("search-result-w-11"));

        // Then
        expect(drawerShown()).toBe(false);
        expect(sidebar().hidden).toBe(true);
        expect((await screen.findByTestId("crumb-current")).textContent).toBe("#57 Prorate seat changes mid-cycle");
      });

      it("Given the drawer open When Pull requests is picked Then the drawer closes and the Pull requests page shows", async () => {
        // Given
        await openDrawer();

        // When
        fireEvent.click(screen.getByTestId("nav-prs"));

        // Then
        expect(sidebar().hidden).toBe(true);
        expect(scrim()).toBeNull();
        expect(await screen.findByTestId("page-prs")).toBeTruthy();
      });

      it("Given the drawer open When Escape is pressed Then the drawer closes and focus is on the Expand button", async () => {
        // Given
        await openDrawer();

        // When
        fireEvent.keyDown(document, { key: "Escape" });

        // Then
        expect(sidebar().hidden).toBe(true);
        expect(scrim()).toBeNull();
        expect(document.activeElement).toBe(expandButton());
      });

      it("Given the drawer open and the search field focused with text When Escape is pressed once Then the drawer closes and focus is on the Expand button", async () => {
        // Given
        await openDrawer();
        const field = screen.getByTestId("search-input") as HTMLInputElement;
        field.focus();
        fireEvent.change(field, { target: { value: "Refund" } });

        // When
        fireEvent.keyDown(field, { key: "Escape" });

        // Then
        expect(sidebar().hidden).toBe(true);
        expect(document.activeElement).toBe(expandButton());
      });

      it("Given the drawer open When the scrim outside it is clicked Then the drawer closes", async () => {
        // Given
        await openDrawer();

        // When
        fireEvent.click(scrim()!);

        // Then
        expect(sidebar().hidden).toBe(true);
        expect(scrim()).toBeNull();
      });

      it("Given the drawer open and a sidebar stored at 400 px When the viewport widens Then the sidebar is in the row at 400 px with no drawer or scrim", async () => {
        // Given
        localStorage.setItem("factorySideW3", "400");
        await openDrawer();

        // When
        resize(false);

        // Then
        expect(sidebar().hidden).toBe(false);
        expect(sidebar().classList.contains("drawer")).toBe(false);
        expect(sidebar().style.width).toBe("400px");
        expect(scrim()).toBeNull();
      });

      it("Given the drawer opened at a narrow viewport When it widens and narrows again Then the drawer stays closed", async () => {
        // Given
        await openDrawer();
        resize(false);

        // When
        resize(true);

        // Then
        expect(sidebar().hidden).toBe(true);
        expect(scrim()).toBeNull();
      });

      it("Given a stored layout and the drawer opened When it is closed by the scrim Then factorySideC and factorySideW3 are as before opening", async () => {
        // Given
        localStorage.setItem("factorySideW3", "400");
        localStorage.setItem("factorySideC", "0");
        const before = stored();
        await openDrawer();

        // When
        fireEvent.click(scrim()!);

        // Then
        expect(before).toEqual({ collapsed: "0", width: "400" });
        expect(stored()).toEqual(before);
      });
    });
  });
});
