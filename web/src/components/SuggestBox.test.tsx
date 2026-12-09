import { screen, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import type { SuggestResult } from "../api/types";
import { alice, catalog } from "../test/fixtures";
import { renderApp, renderWithProviders } from "../test/render";
import { apiError, server } from "../test/server";
import { SuggestBox } from "./SuggestBox";

const SENTENCE = "restart checkout-api in prod, it is stuck";
const NO_MATCH = "No catalog item matched. Pick one below.";
const FAILED = "Couldn't get a suggestion. Try again, or pick an item below.";

const restart: SuggestResult = {
  catalogItemId: "restart-service",
  fields: { service: "checkout-api", environment: "production" },
  confidence: 0.7,
  explanation: "Matched keywords: restart.",
  source: "offline",
};

/** Answers POST /api/suggest with `result` and returns the bodies it got. */
function suggestAnswers(result: SuggestResult): unknown[] {
  const bodies: unknown[] = [];
  server.use(
    http.post("/api/suggest", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json(result);
    }),
  );
  return bodies;
}

function renderBox() {
  return renderWithProviders(<SuggestBox items={catalog.items} />, {
    as: alice,
  });
}

function liveRegion(container: HTMLElement): HTMLElement {
  const region = container.querySelector<HTMLElement>('[aria-live="polite"]');
  if (!region) {
    throw new Error("The suggestion box has no live region.");
  }
  return region;
}

describe("the suggestion box on the catalog page", () => {
  it("posts the description, shows the suggestion and opens the form filled in", async () => {
    const bodies = suggestAnswers(restart);
    const { user, location } = renderApp({ route: "/catalog", as: alice });

    await user.type(
      await screen.findByLabelText("Describe what you need"),
      SENTENCE,
    );
    await user.click(screen.getByRole("button", { name: "Suggest" }));

    const use = await screen.findByRole("link", { name: "Use this suggestion" });
    expect(bodies).toEqual([{ text: SENTENCE }]);
    const result = use.closest<HTMLElement>('[aria-live="polite"]');
    expect(result).not.toBeNull();
    const shown = within(result ?? document.body);
    expect(shown.getByText("Restart a service")).toBeInTheDocument();
    expect(shown.getByText("Offline suggestion")).toBeInTheDocument();
    expect(shown.getByText("70%")).toBeInTheDocument();
    expect(shown.getByText("Matched keywords: restart.")).toBeInTheDocument();

    await user.click(use);

    expect(
      await screen.findByRole("heading", {
        level: 1,
        name: "Restart a service",
      }),
    ).toBeInTheDocument();
    expect(location()).toBe("/new/restart-service");
    expect(screen.getByLabelText("Service")).toHaveValue("checkout-api");
    expect(screen.getByLabelText("Environment")).toHaveValue("production");
    expect(screen.getByLabelText("Reason")).toHaveValue("");
    expect(
      screen.getByText("Filled in from your description. Check each value."),
    ).toBeInTheDocument();
  });
});

describe("SuggestBox", () => {
  it("labels the textarea, limits it to 2000 characters and warns about secrets", () => {
    const { container } = renderBox();

    const textarea = screen.getByLabelText("Describe what you need");
    expect(textarea.tagName).toBe("TEXTAREA");
    expect(textarea).toHaveAttribute("maxlength", "2000");
    expect(textarea).not.toHaveAttribute("placeholder");
    expect(textarea).toHaveAccessibleDescription(
      "Don't paste passwords or tokens here.",
    );
    expect(liveRegion(container)).toBeEmptyDOMElement();
  });

  it("keeps Suggest disabled while the text is empty", async () => {
    const { user } = renderBox();
    const button = screen.getByRole("button", { name: "Suggest" });

    expect(button).toBeDisabled();

    await user.type(screen.getByLabelText("Describe what you need"), "   ");
    expect(button).toBeDisabled();

    await user.type(screen.getByLabelText("Describe what you need"), "vpn");
    expect(button).toBeEnabled();
  });

  it("keeps Suggest disabled for text of next-line characters only", async () => {
    const { user } = renderBox();

    await user.click(screen.getByLabelText("Describe what you need"));
    await user.paste("\u0085\u0085");

    expect(screen.getByLabelText("Describe what you need")).toHaveValue(
      "\u0085\u0085",
    );
    expect(screen.getByRole("button", { name: "Suggest" })).toBeDisabled();
  });

  it("sends the text trimmed", async () => {
    const bodies = suggestAnswers(restart);
    const { user } = renderBox();

    await user.click(screen.getByLabelText("Describe what you need"));
    await user.paste("\u0085  restart it \n");
    await user.click(screen.getByRole("button", { name: "Suggest" }));

    await screen.findByText("Offline suggestion");
    expect(bodies).toEqual([{ text: "restart it" }]);
  });

  it.each([
    { name: "an empty item id", catalogItemId: "" },
    { name: "an item id the catalog does not have", catalogItemId: "teleport" },
  ])("says nothing matched for $name", async ({ catalogItemId }) => {
    suggestAnswers({
      catalogItemId,
      fields: {},
      confidence: 0,
      explanation: "",
      source: "offline",
    });
    const { user, container } = renderBox();

    await user.type(
      screen.getByLabelText("Describe what you need"),
      "what is for lunch today",
    );
    await user.click(screen.getByRole("button", { name: "Suggest" }));

    expect(await screen.findByText(NO_MATCH)).toBeInTheDocument();
    expect(liveRegion(container)).toContainElement(screen.getByText(NO_MATCH));
    expect(
      screen.queryByRole("link", { name: "Use this suggestion" }),
    ).not.toBeInTheDocument();
    expect(screen.queryByText("0%")).not.toBeInTheDocument();
  });

  it("names Claude as the source of a Claude suggestion", async () => {
    suggestAnswers({ ...restart, source: "claude", confidence: 0.92 });
    const { user } = renderBox();

    await user.type(screen.getByLabelText("Describe what you need"), SENTENCE);
    await user.click(screen.getByRole("button", { name: "Suggest" }));

    expect(await screen.findByText("Claude suggestion")).toBeInTheDocument();
    expect(screen.getByText("92%")).toBeInTheDocument();
    expect(screen.queryByText("Offline suggestion")).not.toBeInTheDocument();
  });

  it.each([
    { confidence: 0.666, percent: "67%" },
    { confidence: 0.994, percent: "99%" },
    { confidence: 0.996, percent: "100%" },
    { confidence: 1.7, percent: "100%" },
    { confidence: -0.2, percent: "0%" },
    { confidence: 0, percent: "0%" },
  ])("shows a confidence of $confidence as $percent", async ({
    confidence,
    percent,
  }) => {
    suggestAnswers({ ...restart, confidence });
    const { user } = renderBox();

    await user.type(screen.getByLabelText("Describe what you need"), SENTENCE);
    await user.click(screen.getByRole("button", { name: "Suggest" }));

    expect(await screen.findByText(percent)).toBeInTheDocument();
  });

  it("shows the explanation as plain text, never as markup", async () => {
    suggestAnswers({ ...restart, explanation: "<b>Restart</b> matched." });
    const { user, container } = renderBox();

    await user.type(screen.getByLabelText("Describe what you need"), SENTENCE);
    await user.click(screen.getByRole("button", { name: "Suggest" }));

    expect(
      await screen.findByText("<b>Restart</b> matched."),
    ).toBeInTheDocument();
    expect(container.querySelector("b")).toBeNull();
  });

  it("says so when the suggestion fails, and lets the user try again", async () => {
    server.use(
      http.post("/api/suggest", () =>
        apiError(500, "internal", "Something broke."),
      ),
    );
    const { user, container } = renderBox();

    await user.type(screen.getByLabelText("Describe what you need"), SENTENCE);
    await user.click(screen.getByRole("button", { name: "Suggest" }));

    expect(await screen.findByText(FAILED)).toBeInTheDocument();
    expect(liveRegion(container)).toContainElement(screen.getByText(FAILED));
    expect(screen.getByRole("button", { name: "Suggest" })).toBeEnabled();

    suggestAnswers(restart);
    await user.click(screen.getByRole("button", { name: "Suggest" }));

    expect(await screen.findByText("Offline suggestion")).toBeInTheDocument();
    expect(screen.queryByText(FAILED)).not.toBeInTheDocument();
  });

  it("disables the button while a suggestion is on its way", async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      http.post("/api/suggest", async () => {
        await gate;
        return HttpResponse.json(restart);
      }),
    );
    const { user } = renderBox();

    await user.type(screen.getByLabelText("Describe what you need"), SENTENCE);
    await user.click(screen.getByRole("button", { name: "Suggest" }));

    expect(
      await screen.findByRole("button", { name: "Suggesting…" }),
    ).toBeDisabled();

    release();

    expect(await screen.findByText("Offline suggestion")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Suggest" })).toBeEnabled();
  });
});
