import {
  type SyntheticEvent,
  useEffect,
  useId,
  useRef,
  useState,
} from "react";

import type { CatalogItem, FieldErrorCode, FieldSpec } from "../api/types";
import { trimSpace } from "../lib/text";
import { errorMessage, validateFields } from "../lib/validate";
import { Alert } from "./Alert";
import { Icon } from "./Icon";

type Values = Record<string, string>;
type Errors = Record<string, FieldErrorCode>;

export interface DynamicFormProps {
  item: CatalogItem;
  /** Starting values by field name, read once. They mark the form as prefilled. */
  initialValues?: Values;
  /** The API's field errors for the last submit. A new object shows them. */
  serverErrors?: Errors;
  /** True while the submit is on its way. */
  pending?: boolean;
  /** An error that belongs to no single field. */
  formError?: string;
  /**
   * Called with the fields as the API takes them, once they pass the checks.
   * When it returns a promise, the form takes no second submit until the
   * promise has settled.
   */
  onSubmit: (fields: Record<string, unknown>) => unknown;
}

/** The id of a field's control; its help, unit and error add a suffix. */
function controlId(formId: string, name: string): string {
  return `${formId}-${name}`;
}

function startValues(item: CatalogItem, initial: Values | undefined): Values {
  const values: Values = {};
  for (const field of item.fields) {
    const value =
      initial && Object.hasOwn(initial, field.name)
        ? initial[field.name]
        : undefined;
    values[field.name] = value ?? "";
  }
  return values;
}

/**
 * A form for one catalog item, built from the item's field specs. It owns
 * the values and checks them as the API will; the page owns the submit.
 */
export function DynamicForm({
  item,
  initialValues,
  serverErrors,
  pending = false,
  formError,
  onSubmit,
}: DynamicFormProps) {
  const formId = useId();
  const [values, setValues] = useState(() => startValues(item, initialValues));
  const [errors, setErrors] = useState<Errors>({});
  const [shownServerErrors, setShownServerErrors] = useState(serverErrors);
  /** Fields the user changed since their last check. */
  const changed = useRef(new Set<string>());
  /** True from a submit until its answer: a second click sends nothing. */
  const submitted = useRef(false);

  // A new set of server errors replaces what the fields show. Each one stays
  // until the user edits its field.
  if (serverErrors !== shownServerErrors) {
    setShownServerErrors(serverErrors);
    if (serverErrors) {
      setErrors((current) => ({ ...current, ...serverErrors }));
    }
  }

  useEffect(() => {
    if (!serverErrors) {
      return;
    }
    const first = item.fields.find((field) =>
      Object.hasOwn(serverErrors, field.name),
    );
    if (first) {
      document.getElementById(controlId(formId, first.name))?.focus();
    }
  }, [item, serverErrors, formId]);

  useEffect(() => {
    if (!pending) {
      submitted.current = false;
    }
  }, [pending]);

  const allRequired = item.fields.every((field) => field.required);
  const prefilled =
    initialValues !== undefined &&
    item.fields.some((field) => Object.hasOwn(initialValues, field.name));

  /** The fields as the API takes them, from the raw values of the controls. */
  function payloadOf(current: Values): Record<string, unknown> {
    const fields: Record<string, unknown> = {};
    for (const field of item.fields) {
      const raw = current[field.name] ?? "";
      if (field.type === "int") {
        const control = document.getElementById(controlId(formId, field.name));
        if (control instanceof HTMLInputElement && control.validity.badInput) {
          // The browser holds text that is not a number and reports "".
          fields[field.name] = Number.NaN;
        } else if (raw !== "") {
          fields[field.name] = Number(raw);
        }
      } else if (field.type === "enum") {
        if (raw !== "") {
          fields[field.name] = raw;
        }
      } else {
        const text = trimSpace(raw);
        if (text !== "") {
          fields[field.name] = text;
        }
      }
    }
    return fields;
  }

  function checkField(name: string, current: Values) {
    changed.current.delete(name);
    const code = validateFields(item, payloadOf(current))[name];
    setErrors((shown) => {
      if (shown[name] === code) {
        return shown;
      }
      const next = { ...shown };
      if (code) {
        next[name] = code;
      } else {
        // eslint-disable-next-line @typescript-eslint/no-dynamic-delete -- a field name of this item
        delete next[name];
      }
      return next;
    });
  }

  function handleChange(name: string, value: string) {
    const next = { ...values, [name]: value };
    setValues(next);
    submitted.current = false;
    if (errors[name]) {
      checkField(name, next);
    } else {
      changed.current.add(name);
    }
  }

  function handleBlur(name: string) {
    if (changed.current.has(name)) {
      checkField(name, values);
    }
  }

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending || submitted.current) {
      return;
    }
    const fields = payloadOf(values);
    const found = validateFields(item, fields);
    changed.current.clear();
    setErrors(found);
    const firstInvalid = item.fields.find((field) => found[field.name]);
    if (firstInvalid) {
      document.getElementById(controlId(formId, firstInvalid.name))?.focus();
      return;
    }
    submitted.current = true;
    // A submit can fail before `pending` was ever rendered as true, so the
    // promise, when there is one, also ends the guard.
    const result = onSubmit(fields);
    if (result instanceof Promise) {
      const release = () => {
        submitted.current = false;
      };
      void result.then(release, release);
    }
  }

  function renderControl(field: FieldSpec, describedBy: string) {
    const shared = {
      id: controlId(formId, field.name),
      name: field.name,
      required: field.required,
      "aria-describedby": describedBy,
      "aria-invalid": errors[field.name] ? (true as const) : undefined,
    };
    const value = values[field.name] ?? "";
    const onBlur = () => {
      handleBlur(field.name);
    };

    if (field.type === "enum") {
      return (
        <select
          {...shared}
          className="control"
          value={value}
          onBlur={onBlur}
          onChange={(event) => {
            handleChange(field.name, event.target.value);
          }}
        >
          <option value="">Select an option</option>
          {(field.options ?? []).map((option) => (
            <option key={option} value={option}>
              {option}
            </option>
          ))}
        </select>
      );
    }
    if (field.type === "int") {
      return (
        <div className="control-row">
          <input
            {...shared}
            className="control control-number"
            type="number"
            inputMode="numeric"
            min={field.min}
            max={field.max}
            step="1"
            value={value}
            onBlur={onBlur}
            onChange={(event) => {
              handleChange(field.name, event.target.value);
            }}
          />
          {field.unit && (
            <span className="control-unit" id={`${shared.id}-unit`}>
              {field.unit}
            </span>
          )}
        </div>
      );
    }
    if (field.pattern) {
      // No pattern attribute: browsers compile it with the v flag, where a
      // catalog pattern may not be valid. validateFields checks it instead.
      return (
        <input
          {...shared}
          className="control"
          type="text"
          maxLength={field.maxLength}
          autoCapitalize="none"
          autoCorrect="off"
          autoComplete="off"
          spellCheck={false}
          value={value}
          onBlur={onBlur}
          onChange={(event) => {
            handleChange(field.name, event.target.value);
          }}
        />
      );
    }
    return (
      <textarea
        {...shared}
        className="control"
        rows={4}
        maxLength={field.maxLength}
        value={value}
        onBlur={onBlur}
        onChange={(event) => {
          handleChange(field.name, event.target.value);
        }}
      />
    );
  }

  return (
    <form className="form" noValidate onSubmit={handleSubmit}>
      {prefilled && (
        <p className="form-note form-note-prefilled">
          Filled in from your description. Check each value.
        </p>
      )}
      {allRequired && <p className="form-note">All fields are required.</p>}

      {item.fields.map((field) => {
        const id = controlId(formId, field.name);
        const code = errors[field.name];
        const describedBy = [
          field.help ? `${id}-help` : "",
          field.type === "int" && field.unit ? `${id}-unit` : "",
          `${id}-error`,
        ]
          .filter((part) => part !== "")
          .join(" ");
        return (
          <div className="field" key={field.name}>
            <label className="field-label" htmlFor={id}>
              {field.required || allRequired
                ? field.label
                : `${field.label} (optional)`}
            </label>
            {field.help && (
              <p className="field-help" id={`${id}-help`}>
                {field.help}
              </p>
            )}
            {renderControl(field, describedBy)}
            <p className="field-error" id={`${id}-error`} aria-live="polite">
              {code && (
                <>
                  <Icon name="error" className="field-error-icon" />
                  {errorMessage(code, field)}
                </>
              )}
            </p>
          </div>
        );
      })}

      {formError !== undefined && formError !== "" && (
        <Alert tone="danger">
          <p>{formError}</p>
        </Alert>
      )}
      <div className="form-actions">
        <button className="btn btn-primary" type="submit" disabled={pending}>
          {pending ? "Submitting…" : "Submit request"}
        </button>
      </div>
    </form>
  );
}
