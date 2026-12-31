import { describe, expect, it } from "vitest";
import { issueUrl, pullUrl } from "./text";

describe("issueUrl", () => {
  it("Given a work item without a repo When building its issue link Then there is none", () => {
    // Given
    const workItem = { repo: "", number: 7 };

    // When
    const url = issueUrl(workItem);

    // Then
    expect(url).toBeNull();
  });

  it("Given a work item with a repo and issue 0, as one without a GitHub issue When building its issue link Then there is none", () => {
    // Given
    const workItem = { repo: "acme/web", number: 0 };

    // When
    const url = issueUrl(workItem);

    // Then
    expect(url).toBeNull();
  });

  it("Given a work item with a repo When building its issue link Then it is the issue on GitHub", () => {
    // Given
    const workItem = { repo: "acme/web", number: 7 };

    // When
    const url = issueUrl(workItem);

    // Then
    expect(url).toBe("https://github.com/acme/web/issues/7");
  });
});

describe("pullUrl", () => {
  it("Given no repo When building a PR link Then there is none", () => {
    // Given
    const repo = "";

    // When
    const url = pullUrl(repo, 12);

    // Then
    expect(url).toBeNull();
  });

  it("Given a repo When building a PR link Then it is the PR on GitHub", () => {
    // Given
    const repo = "acme/web";

    // When
    const url = pullUrl(repo, 12);

    // Then
    expect(url).toBe("https://github.com/acme/web/pull/12");
  });
});
