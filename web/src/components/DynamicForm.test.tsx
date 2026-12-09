import { screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import type { CatalogItem } from "../api/types";
import { catalogItem } from "../test/fixtures";
import { renderWithProviders } from "../test/render";
import { DynamicForm } from "./DynamicForm";

const access = catalogItem("access-request");
const devEnvironment = catalogItem("dev-environment");

const validValues = {
  application: "billing-db",
  role: "read",
  justification: "Quarterly audit of invoices",
  duration_days: "30",
};

const withOptional: CatalogItem = {
  id: "note",
  title: "Note",
  description: "A note.",
  approval: { rule: "always" },
  fields: [
    { name: "subject", label: "Subject", type: "text", required: true },
    { name: "notes", label: "Notes", type: "text", required: false },
    { name: "copies", label: "Copies", type: "int", required: false },
    {
      name: "colour",
      label: "Colour",
      type: "enum",
      required: false,
      options: ["red", "blue"],
    },
  ],
};

function renderForm(
  item: CatalogItem = access,
  initialValues?: Record<string, string>,
) {
  const onSubmit = vi.fn<(fields: Record<string, unknown>) => void>();
  const view = renderWithProviders(
    <DynamicForm item={item} initialValues={initialValues} onSubmit={onSubmit} />,
  );
  return { ...view, onSubmit };
}

function submitButton(): HTMLElement {
  return screen.getByRole("button", { name: "Submit request" });
}

describe("DynamicForm controls", () => {
  it("labels every field of the access request", () => {
    renderForm();

    for (const label of ["Application", "Role", "Justification", "Duration"]) {
      expect(screen.getByLabelText(label)).toBeRequired();
    }
    expect(screen.getByText("All fields are required.")).toBeInTheDocument();
  });

  it("renders Application as a select with a placeholder option and the 5 options", () => {
    renderForm();

    const select = screen.getByLabelText("Application");
    const options = within(select).getAllByRole<HTMLOptionElement>("option");

    expect(select.tagName).toBe("SELECT");
    expect(options.map((option) => option.textContent)).toEqual([
      "Select an option",
      "billing-db",
      "crm",
      "grafana",
      "github-org",
      "vpn",
    ]);
    expect(options[0]).toHaveValue("");
    expect(select).toHaveValue("");
  });

  it("renders Duration as a number input from 1 to 90, with its unit", () => {
    renderForm();

    const duration = screen.getByLabelText("Duration");

    expect(duration).toHaveAttribute("type", "number");
    expect(duration).toHaveAttribute("min", "1");
    expect(duration).toHaveAttribute("max", "90");
    expect(duration).toHaveAttribute("step", "1");
    expect(duration).toHaveAttribute("inputmode", "numeric");
    // The empty error slot is described too, and adds a space.
    expect(duration).toHaveAccessibleDescription(/^days\s*$/);
  });

  it("renders Justification as a textarea of at most 500 characters, with its help", () => {
    renderForm();

    const justification = screen.getByLabelText("Justification");

    expect(justification.tagName).toBe("TEXTAREA");
    expect(justification).toHaveAttribute("maxlength", "500");
    expect(justification).toHaveAttribute("rows", "4");
    expect(justification).toHaveAccessibleDescription(
      /^Why you need this access\.\s*$/,
    );
  });

  it("renders a text field with a pattern as a plain text input", () => {
    renderForm(devEnvironment);

    const name = screen.getByLabelText("Name");

    expect(name.tagName).toBe("INPUT");
    expect(name).toHaveAttribute("type", "text");
    expect(name).not.toHaveAttribute("pattern");
    expect(name).not.toHaveAttribute("maxlength");
    expect(name).toHaveAttribute("autocapitalize", "none");
    expect(name).toHaveAttribute("autocorrect", "off");
    expect(name).toHaveAttribute("spellcheck", "false");
    expect(name).toHaveAttribute("autocomplete", "off");
    expect(name).toHaveAccessibleDescription(
      /^Lowercase letters, digits and dashes; starts with a letter; 3 to 31 characters\.\s*$/,
    );
  });

  it("uses no placeholder attribute and turns the browser's own validation off", () => {
    const { container } = renderForm(devEnvironment);

    expect(container.querySelectorAll("[placeholder]")).toHaveLength(0);
    expect(container.querySelector("form")).toHaveAttribute("novalidate");
  });

  it("marks optional fields in their labels when not every field is required", () => {
    renderForm(withOptional);

    expect(screen.getByLabelText("Subject")).toBeRequired();
    expect(screen.getByLabelText("Notes (optional)")).not.toBeRequired();
    expect(screen.getByLabelText("Copies (optional)")).not.toBeRequired();
    expect(screen.getByLabelText("Colour (optional)")).not.toBeRequired();
    expect(
      screen.queryByText("All fields are required."),
    ).not.toBeInTheDocument();
  });

  it("starts from the initial values and says where they came from", () => {
    renderForm(access, { application: "crm", duration_days: "14" });

    expect(screen.getByLabelText("Application")).toHaveValue("crm");
    expect(screen.getByLabelText("Duration")).toHaveValue(14);
    expect(screen.getByLabelText("Role")).toHaveValue("");
    expect(
      screen.getByText("Filled in from your description. Check each value."),
    ).toBeInTheDocument();
  });

  it("shows no prefilled notice without initial values", () => {
    renderForm(access, {});

    expect(
      screen.queryByText("Filled in from your description. Check each value."),
    ).not.toBeInTheDocument();
  });
});

describe("DynamicForm errors", () => {
  it("has one empty, polite error slot per field, linked to its control", () => {
    const { container } = renderForm();

    const slots = container.querySelectorAll('.field [aria-live="polite"]');
    expect(slots).toHaveLength(4);
    for (const slot of slots) {
      expect(slot).toBeEmptyDOMElement();
    }

    const application = screen.getByLabelText("Application");
    const described = application.getAttribute("aria-describedby") ?? "";
    expect(described.split(" ")).toHaveLength(1);
    expect(container.querySelector(`[id="${described}"]`)).toBe(slots[0]);
    expect(application).not.toHaveAttribute("aria-invalid");
  });

  it("lists the help, the unit and the error slot in aria-describedby, only those that exist", () => {
    renderForm();

    const count = (label: string) =>
      (screen.getByLabelText(label).getAttribute("aria-describedby") ?? "")
        .split(" ")
        .filter((id) => id !== "").length;

    expect(count("Application")).toBe(1);
    expect(count("Justification")).toBe(2);
    expect(count("Duration")).toBe(2);
  });

  it("shows \"At least 10 characters\" when Justification loses focus with \"short\"", async () => {
    const { user } = renderForm();
    const justification = screen.getByLabelText("Justification");

    await user.type(justification, "short");
    expect(
      screen.queryByText("At least 10 characters"),
    ).not.toBeInTheDocument();

    await user.tab();

    const message = screen.getByText("At least 10 characters");
    expect(message.closest('[aria-live="polite"]')).not.toBeNull();
    expect(message.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
    expect(justification).toHaveAttribute("aria-invalid", "true");
    expect(justification).toHaveAccessibleDescription(
      "Why you need this access. At least 10 characters",
    );
  });

  it("checks a field with an error again on every change", async () => {
    const { user } = renderForm();
    const justification = screen.getByLabelText("Justification");
    await user.type(justification, "short");
    await user.tab();
    expect(screen.getByText("At least 10 characters")).toBeInTheDocument();

    await user.type(justification, "er th");
    expect(
      screen.queryByText("At least 10 characters"),
    ).not.toBeInTheDocument();
    expect(justification).not.toHaveAttribute("aria-invalid");

    // Without an error the field waits for the next blur again.
    await user.clear(justification);
    expect(screen.queryByText("Required")).not.toBeInTheDocument();
    await user.tab();
    expect(screen.getByText("Required")).toBeInTheDocument();
    expect(justification).toHaveAttribute("aria-invalid", "true");
  });

  it("shows no error when the user only moves through untouched fields", async () => {
    const { user } = renderForm();

    await user.tab();
    await user.tab();
    await user.tab();
    await user.tab();
    await user.tab();

    expect(screen.queryByText("Required")).not.toBeInTheDocument();
  });

  it("on an empty submit shows every error, focuses the first invalid field and sends nothing", async () => {
    const { user, onSubmit } = renderForm();

    await user.click(submitButton());

    expect(screen.getAllByText("Required")).toHaveLength(4);
    expect(screen.getByLabelText("Application")).toHaveFocus();
    for (const label of ["Application", "Role", "Justification", "Duration"]) {
      expect(screen.getByLabelText(label)).toHaveAttribute(
        "aria-invalid",
        "true",
      );
    }
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("focuses the first invalid field in form order, not the first field", async () => {
    const { user, onSubmit } = renderForm(access, {
      ...validValues,
      justification: "short",
      duration_days: "91",
    });

    await user.click(submitButton());

    expect(screen.getByText("At least 10 characters")).toBeInTheDocument();
    expect(screen.getByText("At most 90")).toBeInTheDocument();
    expect(screen.getByLabelText("Justification")).toHaveFocus();
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it.each([
    { typed: "0", message: "At least 1" },
    { typed: "91", message: "At most 90" },
    { typed: "1.5", message: "Whole number only" },
  ])("says \"$message\" for a duration of $typed", async ({ typed, message }) => {
    const { user } = renderForm();

    await user.type(screen.getByLabelText("Duration"), typed);
    await user.tab();

    expect(screen.getByText(message)).toBeInTheDocument();
  });

  it("says \"Whole number only\" when the browser reports text in the number input", async () => {
    const { user, onSubmit } = renderForm(access, {
      ...validValues,
      duration_days: "",
    });
    Object.defineProperty(screen.getByLabelText("Duration"), "validity", {
      configurable: true,
      value: { badInput: true },
    });

    await user.click(submitButton());

    expect(screen.getByText("Whole number only")).toBeInTheDocument();
    expect(screen.getByLabelText("Duration")).toHaveFocus();
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("says \"Doesn't match the required format\" for a name that breaks the pattern", async () => {
    const { user } = renderForm(devEnvironment);

    await user.type(screen.getByLabelText("Name"), "Feature X");
    await user.tab();

    expect(
      screen.getByText("Doesn't match the required format"),
    ).toBeInTheDocument();
    expect(screen.getByLabelText("Name")).toHaveAttribute(
      "aria-invalid",
      "true",
    );
  });
});

describe("DynamicForm submit", () => {
  it("sends ints as numbers and text trimmed", async () => {
    const { user, onSubmit } = renderForm();

    await user.selectOptions(
      screen.getByLabelText("Application"),
      "billing-db",
    );
    await user.selectOptions(screen.getByLabelText("Role"), "read");
    await user.type(
      screen.getByLabelText("Justification"),
      "  Quarterly audit of invoices  ",
    );
    await user.type(screen.getByLabelText("Duration"), "30");
    await user.click(submitButton());

    expect(onSubmit).toHaveBeenCalledTimes(1);
    expect(onSubmit).toHaveBeenCalledWith({
      application: "billing-db",
      role: "read",
      justification: "Quarterly audit of invoices",
      duration_days: 30,
    });
    expect(onSubmit.mock.calls[0]?.[0].duration_days).toBeTypeOf("number");
    expect(screen.queryByText("Required")).not.toBeInTheDocument();
  });

  it("leaves empty optional fields out of what it sends", async () => {
    const { user, onSubmit } = renderForm(withOptional, {
      subject: "Hello",
      notes: "   ",
    });

    await user.click(submitButton());

    expect(onSubmit).toHaveBeenCalledWith({ subject: "Hello" });
  });

  it("calls onSubmit once for a double click", async () => {
    const { user, onSubmit } = renderForm(access, validValues);

    await user.dblClick(submitButton());

    expect(onSubmit).toHaveBeenCalledTimes(1);
  });

  it("reads \"Submitting…\" and is disabled while pending", () => {
    renderWithProviders(
      <DynamicForm
        item={access}
        initialValues={validValues}
        pending
        onSubmit={vi.fn()}
      />,
    );

    expect(screen.getByRole("button", { name: "Submitting…" })).toBeDisabled();
    expect(
      screen.queryByRole("button", { name: "Submit request" }),
    ).not.toBeInTheDocument();
  });

  it("can submit again after a pending submit has ended", async () => {
    const onSubmit = vi.fn();
    const form = (pending: boolean) => (
      <DynamicForm
        item={access}
        initialValues={validValues}
        pending={pending}
        onSubmit={onSubmit}
      />
    );
    const { user, rerender } = renderWithProviders(form(false));

    await user.click(submitButton());
    rerender(form(true));
    rerender(form(false));
    await user.click(submitButton());

    expect(onSubmit).toHaveBeenCalledTimes(2);
  });

  it("can submit again once the promise onSubmit returned has settled", async () => {
    const onSubmit = vi.fn(() => Promise.resolve());
    const { user } = renderWithProviders(
      <DynamicForm item={access} initialValues={validValues} onSubmit={onSubmit} />,
    );

    await user.click(submitButton());
    await user.click(submitButton());

    expect(onSubmit).toHaveBeenCalledTimes(2);
  });

  it("shows the form error in an alert above the button", () => {
    renderWithProviders(
      <DynamicForm
        item={access}
        formError="Couldn't reach the server."
        onSubmit={vi.fn()}
      />,
    );

    const alert = screen.getByRole("alert");
    expect(alert).toHaveTextContent("Couldn't reach the server.");
    expect(
      alert.compareDocumentPosition(submitButton()) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });
});

describe("DynamicForm server errors", () => {
  function formWith(serverErrors?: Record<string, "too_short" | "too_large">) {
    return (
      <DynamicForm
        item={access}
        initialValues={validValues}
        serverErrors={serverErrors}
        onSubmit={vi.fn()}
      />
    );
  }

  it("shows a server error under its field and focuses the first one", () => {
    const { rerender } = renderWithProviders(formWith());

    rerender(formWith({ duration_days: "too_large", justification: "too_short" }));

    expect(screen.getByText("At least 10 characters")).toBeInTheDocument();
    expect(screen.getByText("At most 90")).toBeInTheDocument();
    expect(screen.getByLabelText("Justification")).toHaveFocus();
    expect(screen.getByLabelText("Justification")).toHaveAttribute(
      "aria-invalid",
      "true",
    );
  });

  it("keeps a server error until the user edits that field", async () => {
    const { user, rerender } = renderWithProviders(formWith());
    rerender(formWith({ justification: "too_short" }));
    const message = "At least 10 characters";

    await user.tab();
    expect(screen.getByText(message)).toBeInTheDocument();

    await user.type(screen.getByLabelText("Duration"), "1");
    await user.tab();
    expect(screen.getByText(message)).toBeInTheDocument();

    await user.type(screen.getByLabelText("Justification"), " for Q4");
    expect(screen.queryByText(message)).not.toBeInTheDocument();
    expect(screen.getByLabelText("Justification")).not.toHaveAttribute(
      "aria-invalid",
    );
  });
});
