import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { TrackerLinks } from "./TrackerLinks";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const ISSUE_URL = "https://github.com/o/r/issues/937";

describe("TrackerLinks", () => {
  it("Given a github link for o/r#937 When it renders Then it shows #937 with the GitHub mark linking to the issue url", () => {
    // When
    const { container } = render(<TrackerLinks links={[{ tracker: "github", key: "o/r#937", url: ISSUE_URL }]} />);

    // Then
    const link = screen.getByRole("link");
    expect(link.textContent).toBe("#937");
    expect(link.getAttribute("href")).toBe(ISSUE_URL);
    expect(container.querySelector('[data-testid="github-mark"]')).not.toBeNull();
  });

  it("Given a jira link PROJ-12 When it renders Then it shows the key as a link without the GitHub mark", () => {
    // When
    const { container } = render(<TrackerLinks links={[{ tracker: "jira", key: "PROJ-12", url: "https://jira.example/browse/PROJ-12" }]} />);

    // Then
    const link = screen.getByRole("link");
    expect(link.textContent).toBe("PROJ-12");
    expect(link.getAttribute("href")).toBe("https://jira.example/browse/PROJ-12");
    expect(container.querySelector('[data-testid="github-mark"]')).toBeNull();
  });

  it("Given a link without a url When it renders Then it shows the key as plain text, not a link", () => {
    // When
    render(<TrackerLinks links={[{ tracker: "jira", key: "PROJ-12", url: null }]} />);

    // Then
    expect(screen.queryByRole("link")).toBeNull();
    expect(screen.getByText("PROJ-12")).toBeTruthy();
  });

  it("Given a link whose url is not https When it renders Then it shows the key as plain text, not a link", () => {
    // When
    render(<TrackerLinks links={[{ tracker: "jira", key: "PROJ-12", url: "javascript:alert(1)" }]} />);

    // Then
    expect(screen.queryByRole("link")).toBeNull();
  });

  it("Given a link whose url cannot be parsed When it renders Then it shows the key as plain text, not a link", () => {
    // When
    render(<TrackerLinks links={[{ tracker: "jira", key: "PROJ-12", url: "https://" }]} />);

    // Then
    expect(screen.queryByRole("link")).toBeNull();
    expect(screen.getByText("PROJ-12")).toBeTruthy();
  });

  it("Given a browser without URL.canParse When a jira link renders Then it shows the key as a link", () => {
    // Given
    const CurrentURL = URL;
    vi.stubGlobal("URL", function OlderURL(url: string) {
      return new CurrentURL(url);
    });
    expect("canParse" in URL).toBe(false);

    // When
    render(<TrackerLinks links={[{ tracker: "jira", key: "PROJ-12", url: "https://jira.example/browse/PROJ-12" }]} />);

    // Then
    expect(screen.getByRole("link").getAttribute("href")).toBe("https://jira.example/browse/PROJ-12");
  });

  it("Given a jira link on this machine's IPv4 address written as IPv6 When it renders Then it shows the key as a link", () => {
    // When
    render(<TrackerLinks links={[{ tracker: "jira", key: "PROJ-12", url: "http://[::ffff:127.0.0.1]:8080/browse/PROJ-12" }]} />);

    // Then
    expect(screen.getByRole("link").getAttribute("href")).toBe("http://[::ffff:7f00:1]:8080/browse/PROJ-12");
  });

  it.each(["http://localhost:8080/browse/PROJ-12", "http://127.0.0.2:8080/browse/PROJ-12", "http://[::1]:8080/browse/PROJ-12"])(
    "Given a jira link on this machine, %s When it renders Then it shows the key as a link",
    (url) => {
      // When
      render(<TrackerLinks links={[{ tracker: "jira", key: "PROJ-12", url }]} />);

      // Then
      expect(screen.getByRole("link").getAttribute("href")).toBe(url);
    },
  );

  it.each(["http://jira.example/browse/PROJ-12", "http://127.0.0.1.example/browse/PROJ-12", "http://localhost.example/browse/PROJ-12", "http://[::ffff:128.0.0.1]/browse/PROJ-12"])(
    "Given a jira link over http to another machine, %s When it renders Then it shows the key as plain text, not a link",
    (url) => {
      // When
      render(<TrackerLinks links={[{ tracker: "jira", key: "PROJ-12", url }]} />);

      // Then
      expect(screen.queryByRole("link")).toBeNull();
      expect(screen.getByText("PROJ-12")).toBeTruthy();
    },
  );

  it("Given no links When it renders Then it draws nothing", () => {
    // When
    const { container } = render(<TrackerLinks links={[]} />);

    // Then
    expect(container.innerHTML).toBe("");
  });
});
