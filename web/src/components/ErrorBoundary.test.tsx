import { render, screen } from "@testing-library/react";
import { userEvent } from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import { ErrorBoundary } from "./ErrorBoundary";

function Broken(): never {
  throw new Error("This page is broken.");
}

/** React reports the caught error on the console; these tests expect it. */
function silenceConsoleError() {
  return vi.spyOn(console, "error").mockImplementation(() => undefined);
}

describe("ErrorBoundary", () => {
  it("shows its children when nothing throws", () => {
    render(
      <ErrorBoundary>
        <p>All good.</p>
      </ErrorBoundary>,
    );

    expect(screen.getByText("All good.")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("shows a short message in place of a page that throws", () => {
    const consoleError = silenceConsoleError();

    render(
      <ErrorBoundary>
        <Broken />
      </ErrorBoundary>,
    );

    expect(
      screen.getByRole("heading", { level: 1, name: "Something went wrong" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent(
      "This page could not be shown.",
    );
    expect(screen.queryByText("This page is broken.")).not.toBeInTheDocument();
    expect(consoleError).toHaveBeenCalled();
  });

  it("reloads the page from the Reload button", async () => {
    silenceConsoleError();
    const reload = vi.fn();
    vi.stubGlobal("location", { reload });
    const user = userEvent.setup();
    render(
      <ErrorBoundary>
        <Broken />
      </ErrorBoundary>,
    );

    await user.click(screen.getByRole("button", { name: "Reload" }));

    expect(reload).toHaveBeenCalledTimes(1);
  });
});
