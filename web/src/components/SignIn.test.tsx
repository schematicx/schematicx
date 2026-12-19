import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { NoPassword } from "./SignIn";

afterEach(cleanup);

describe("NoPassword", () => {
  it("Given a notice When rendered Then the notice shows above the setup instructions", () => {
    // Given
    render(<NoPassword notice="Your session ended." />);

    // Then
    const notes = screen.getAllByText(/./, { selector: "p" }).map((p) => p.textContent);
    expect(notes).toEqual(["Your session ended.", "No password is set yet. Open the sign-in link the server printed when it started."]);
  });

  it("Given no notice When rendered Then only the setup instructions show", () => {
    // Given
    render(<NoPassword />);

    // Then
    expect(screen.getAllByText(/./, { selector: "p" })).toHaveLength(1);
  });
});
