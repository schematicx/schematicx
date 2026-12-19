import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { pageTheme } from "../lib/theme";
import { AccountMenu } from "./AccountMenu";

beforeEach(() => pageTheme().set("dark"));
afterEach(() => {
  cleanup();
  localStorage.clear();
});

const mount = (onSignOut = () => {}) => render(<AccountMenu onSignOut={onSignOut} />);
const openMenu = () => fireEvent.click(screen.getByRole("button", { name: "Account menu" }));

describe("account row", () => {
  it("Given the account menu When rendered Then the row is an avatar, Account and the ⋯ button, with no subtitle", () => {
    // When
    mount();

    // Then
    const row = document.querySelector(".account-row")!;
    expect([...row.children].map((el) => el.className)).toEqual(["avatar", "account-text", "account-button"]);
    expect(row.querySelector(".account-name")!.textContent).toBe("Account");
    expect(screen.getByRole("button", { name: "Account menu" }).textContent).toBe("⋯");
    expect(document.querySelector(".account-sub")).toBeNull();
  });

  it("Given the account menu When rendered Then it shows no demo identity", () => {
    // When
    mount();

    // Then
    expect(screen.queryByText(/jdoe|acathorp/i)).toBeNull();
  });
});

describe("menu", () => {
  it("Given the closed menu When the button is pressed Then Appearance and the three themes show, and no Settings", () => {
    // Given
    mount();

    // When
    openMenu();

    // Then
    expect(screen.getByText("APPEARANCE")).toBeTruthy();
    expect(screen.getAllByRole("menuitemradio").map((i) => i.textContent?.replace("✓", ""))).toEqual(["Light", "Dark", "System"]);
    expect(screen.queryByText(/settings/i)).toBeNull();
  });

  it("Given the closed menu When the button is pressed Then it offers no Change password", () => {
    // Given
    mount();

    // When
    openMenu();

    // Then
    expect(screen.queryByText(/change password/i)).toBeNull();
  });

  it("Given the dark appearance When the menu opens Then only Dark is checked", () => {
    // Given
    mount();

    // When
    openMenu();

    // Then
    expect(screen.getAllByRole("menuitemradio").map((i) => i.getAttribute("aria-checked"))).toEqual(["false", "true", "false"]);
  });

  it.each([
    ["Light", "light"],
    ["System", "system"],
  ])("Given the menu When choosing %s Then the theme is applied and saved, the menu closes, and the check moves", (name, appearance) => {
    // Given
    mount();
    openMenu();

    // When
    fireEvent.click(screen.getByRole("menuitemradio", { name: new RegExp(name) }));

    // Then
    expect(localStorage.getItem("factoryAppearance")).toBe(appearance);
    expect(screen.queryByRole("menu")).toBeNull();
    openMenu();
    expect(screen.getByRole("menuitemradio", { name: new RegExp(name) }).getAttribute("aria-checked")).toBe("true");
  });

  it("Given the menu When choosing Light Then the page's data-theme becomes light at once", () => {
    // Given
    mount();
    openMenu();

    // When
    fireEvent.click(screen.getByRole("menuitemradio", { name: /Light/ }));

    // Then
    expect(document.documentElement.dataset.theme).toBe("light");
  });

  it("Given an open menu When pressing outside Then it closes", () => {
    // Given
    mount();
    openMenu();

    // When
    fireEvent.mouseDown(document.body);

    // Then
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("Given an open menu When pressing Escape Then it closes", () => {
    // Given
    mount();
    openMenu();

    // When
    fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });

    // Then
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("Given an open menu When pressing Escape Then focus returns to the menu button", () => {
    // Given
    mount();
    openMenu();

    // When
    fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });

    // Then
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Account menu" }));
  });

  it("Given focus on System in the open menu When choosing it Then focus returns to the menu button", () => {
    // Given
    mount();
    openMenu();
    const system = screen.getByRole("menuitemradio", { name: /System/ });
    act(() => system.focus());

    // When
    fireEvent.click(system);

    // Then
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Account menu" }));
  });
});

describe("keyboard", () => {
  const items = () => [...screen.getAllByRole("menuitemradio"), ...screen.getAllByRole("menuitem")];

  it("Given the closed menu When it opens Then focus moves to its first item", () => {
    // Given
    mount();

    // When
    openMenu();

    // Then
    expect(document.activeElement).toBe(items()[0]);
  });

  it("Given focus on the first item When the up arrow is pressed Then focus wraps to the last item", () => {
    // Given
    mount();
    openMenu();

    // When
    fireEvent.keyDown(items()[0]!, { key: "ArrowUp" });

    // Then
    expect(document.activeElement).toBe(items().at(-1));
  });

  it("Given focus on the first item When the down arrow is pressed Then focus moves to the second item", () => {
    // Given
    mount();
    openMenu();

    // When
    fireEvent.keyDown(items()[0]!, { key: "ArrowDown" });

    // Then
    expect(document.activeElement).toBe(items()[1]);
  });

  it("Given focus on the last item When the down arrow is pressed Then focus wraps to the first item", () => {
    // Given
    mount();
    openMenu();
    items().at(-1)!.focus();

    // When
    fireEvent.keyDown(items().at(-1)!, { key: "ArrowDown" });

    // Then
    expect(document.activeElement).toBe(items()[0]);
  });

  it("Given focus on the second item When the up arrow is pressed Then focus moves to the first item", () => {
    // Given
    mount();
    openMenu();
    items()[1]!.focus();

    // When
    fireEvent.keyDown(items()[1]!, { key: "ArrowUp" });

    // Then
    expect(document.activeElement).toBe(items()[0]);
  });

  it("Given focus on the first item When a letter key is pressed Then focus stays and the key is not consumed", () => {
    // Given
    mount();
    openMenu();

    // When
    const notPrevented = fireEvent.keyDown(items()[0]!, { key: "a" });

    // Then
    expect(document.activeElement).toBe(items()[0]);
    expect(notPrevented).toBe(true);
  });

  it("Given the open menu When an arrow key is pressed Then the key is consumed so the page does not scroll", () => {
    // Given
    mount();
    openMenu();

    // When
    const notPrevented = fireEvent.keyDown(items()[0]!, { key: "ArrowDown" });

    // Then
    expect(notPrevented).toBe(false);
  });
});

describe("outside press", () => {
  it("Given an open menu When pressing inside the menu Then it stays open", () => {
    // Given
    mount();
    openMenu();

    // When
    fireEvent.mouseDown(screen.getByText("APPEARANCE"));

    // Then
    expect(screen.getByRole("menu")).toBeTruthy();
  });
});

describe("sign out", () => {
  it("Given the open menu When Sign out is chosen Then onSignOut is called and the menu closes", () => {
    // Given
    let signedOut = 0;
    mount(() => signedOut++);
    openMenu();

    // When
    fireEvent.click(screen.getByRole("menuitem", { name: "Sign out" }));

    // Then
    expect(signedOut).toBe(1);
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("Given the open menu When rendered Then a separator sets Sign out apart after the themes", () => {
    // Given
    mount();

    // When
    openMenu();

    // Then
    const menu = screen.getByRole("menu");
    const order = [...menu.querySelectorAll("[role]")].map((el) => el.getAttribute("role"));
    expect(order).toEqual(["menuitemradio", "menuitemradio", "menuitemradio", "separator", "menuitem"]);
    expect(screen.getByRole("menuitem").textContent).toBe("Sign out");
  });
});

describe("focus leaving", () => {
  const mountWithOutside = () => {
    render(
      <>
        <AccountMenu onSignOut={() => {}} />
        <button type="button">Resize sidebar</button>
      </>,
    );
  };

  it("Given an open menu When focus moves to a control outside it Then the menu closes", () => {
    // Given
    mountWithOutside();
    openMenu();

    // When
    act(() => screen.getByRole("button", { name: "Resize sidebar" }).focus());

    // Then
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("Given an open menu When focus moves to another item inside it Then the menu stays open", () => {
    // Given
    mountWithOutside();
    openMenu();

    // When
    act(() => screen.getByRole("menuitemradio", { name: /Dark/ }).focus());

    // Then
    expect(screen.getByRole("menu")).toBeTruthy();
  });
});
