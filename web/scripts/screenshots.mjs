// Takes the README screenshots: 5 pages x 2 widths x 2 themes = 20 PNG files
// in examples/screenshots/ at the repo root, whatever the working directory.
//
// Needs the dev stack (go run ./cmd/devstack) and Vite (npm run dev) running.
// Run it with: npm run screenshots
//
// Settings (environment variables, with the local defaults):
//   WEB_URL  http://localhost:5173   the Vite dev server
//   API_URL  http://localhost:8080   the API of the dev stack
//   IDP_URL  http://localhost:9000   the dev token issuer
//
// It drives the Edge (or Chrome) that is already installed and never downloads
// a browser. It creates the requests it shows through the API, each with a
// fixed Idempotency-Key, so a second run adds nothing.

/* global document, window -- used only in functions Playwright runs in the page */
import { mkdir } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { chromium } from "playwright-core";

const WEB_URL = baseUrl("WEB_URL", "http://localhost:5173");
const API_URL = baseUrl("API_URL", "http://localhost:8080");
const IDP_URL = baseUrl("IDP_URL", "http://localhost:9000");

const OUT_DIR = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "../../examples/screenshots",
);

const WIDTHS = [
  { width: 1280, height: 800 },
  { width: 390, height: 844 },
];
const THEMES = ["light", "dark"];
const SENTENCE = "restart checkout-api in prod, it is stuck";
const SESSION_KEY = "ops-session";
const RUN_TIMEOUT_MS = 60_000;

function baseUrl(name, fallback) {
  const value = (process.env[name] ?? "").trim();
  return (value === "" ? fallback : value).replace(/\/+$/, "");
}

/** A token for one demo user from the dev token issuer. */
async function devToken(username) {
  const response = await fetch(`${IDP_URL}/token`, {
    method: "POST",
    headers: { Accept: "application/json" },
    body: new URLSearchParams({ username }),
  });
  if (!response.ok) {
    throw new Error(
      `The token issuer answered ${response.status} for ${username}.`,
    );
  }
  const body = await response.json();
  if (typeof body.access_token !== "string" || body.access_token === "") {
    throw new Error(`The token issuer sent no token for ${username}.`);
  }
  return body.access_token;
}

/** The session the app keeps in sessionStorage, read from the token. */
function sessionOf(token) {
  const payload = JSON.parse(
    Buffer.from(token.split(".")[1] ?? "", "base64url").toString("utf8"),
  );
  return {
    token,
    sub: payload.sub,
    name: payload.name,
    groups: Array.isArray(payload.groups) ? payload.groups : [],
    expiresAt: payload.exp * 1000,
  };
}

async function api(method, route, token, { body, idempotencyKey } = {}) {
  const headers = {
    Accept: "application/json",
    Authorization: `Bearer ${token}`,
  };
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
  }
  if (idempotencyKey !== undefined) {
    headers["Idempotency-Key"] = idempotencyKey;
  }
  const response = await fetch(`${API_URL}${route}`, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await response.text();
  if (!response.ok) {
    throw new Error(`${method} ${route} answered ${response.status}: ${text}`);
  }
  return JSON.parse(text);
}

function submit(token, idempotencyKey, catalogItemId, fields) {
  return api("POST", "/api/requests", token, {
    idempotencyKey,
    body: { catalogItemId, fields },
  });
}

/**
 * The requests the pictures show. Alice's staging restart needs no approval
 * and runs to the end. Her access request waits for an approver, so Bob has
 * it on his page. Returns the id of the succeeded request.
 */
async function seed(aliceToken) {
  const restart = await submit(
    aliceToken,
    "screenshots-restart-staging",
    "restart-service",
    {
      service: "billing-worker",
      environment: "staging",
      reason: "Queue is not draining after the config change",
    },
  );
  await submit(aliceToken, "screenshots-access-crm", "access-request", {
    application: "crm",
    role: "read",
    justification: "Preparing the customer renewal report for Q1",
    duration_days: 14,
  });

  const deadline = Date.now() + RUN_TIMEOUT_MS;
  for (;;) {
    const { request } = await api(
      "GET",
      `/api/requests/${encodeURIComponent(restart.id)}`,
      aliceToken,
    );
    if (request.status === "succeeded") {
      return restart.id;
    }
    if (request.status === "failed" || Date.now() > deadline) {
      throw new Error(
        `The seeded restart is "${request.status}", not "succeeded".`,
      );
    }
    await new Promise((resolve) => setTimeout(resolve, 500));
  }
}

function heading(page, name) {
  return page.getByRole("heading", { level: 1, name });
}

/** The five pages: who looks at them, where they are, when they are ready. */
function pages(succeededId) {
  return [
    {
      name: "catalog",
      user: "alice",
      route: "/catalog",
      async ready(page) {
        await heading(page, "Catalog").waitFor();
        await page.getByLabel("Describe what you need").fill(SENTENCE);
        await page.getByRole("button", { name: "Suggest" }).click();
        await page.getByRole("link", { name: "Use this suggestion" }).waitFor();
      },
    },
    {
      name: "new-request",
      user: "alice",
      route: "/new/restart-service",
      async ready(page) {
        await heading(page, "Restart a service").waitFor();
        await page.getByLabel("Service").selectOption("checkout-api");
        await page.getByLabel("Environment").selectOption("production");
        await page.getByLabel("Reason").fill("Stuck after the last deploy");
      },
    },
    {
      name: "my-requests",
      user: "alice",
      route: "/requests",
      async ready(page) {
        await heading(page, "My requests").waitFor();
        await page.getByRole("table").waitFor();
      },
    },
    {
      name: "request-detail",
      user: "alice",
      route: `/requests/${encodeURIComponent(succeededId)}`,
      async ready(page) {
        await page.locator(".page-head .chip", { hasText: "Succeeded" }).waitFor();
        await page.getByRole("list", { name: "Timeline" }).waitFor();
      },
    },
    {
      name: "approvals",
      user: "bob",
      route: "/approvals",
      async ready(page) {
        await heading(page, "Approvals").waitFor();
        await page.getByRole("listitem").first().waitFor();
      },
    },
  ];
}

async function launch() {
  let lastError;
  for (const channel of ["msedge", "chrome"]) {
    try {
      return await chromium.launch({ channel, headless: true });
    } catch (error) {
      lastError = error;
    }
  }
  throw new Error("Neither Edge nor Chrome could be started.", {
    cause: lastError,
  });
}

async function shoot(browser, session, target, { width, height }, theme) {
  const file = `${target.name}-${width}-${theme}.png`;
  const context = await browser.newContext({
    viewport: { width, height },
    deviceScaleFactor: 1,
    colorScheme: theme,
    reducedMotion: "reduce",
  });
  try {
    await context.addInitScript(
      ([key, value]) => {
        window.sessionStorage.setItem(key, value);
      },
      [SESSION_KEY, JSON.stringify(session)],
    );
    const page = await context.newPage();
    page.setDefaultTimeout(15_000);
    const errors = [];
    page.on("console", (message) => {
      if (message.type() === "error") {
        errors.push(message.text());
      }
    });
    page.on("pageerror", (error) => {
      errors.push(String(error));
    });

    await page.goto(`${WEB_URL}${target.route}?theme=${theme}&motion=0`, {
      waitUntil: "networkidle",
    });
    await target.ready(page);
    await page.waitForLoadState("networkidle");
    await page.evaluate(() => document.fonts.ready);

    const size = await page.evaluate(() => ({
      scrollWidth: document.documentElement.scrollWidth,
      clientWidth: document.documentElement.clientWidth,
    }));
    if (size.scrollWidth > size.clientWidth) {
      throw new Error(
        `${file}: the page scrolls sideways (${size.scrollWidth} > ${size.clientWidth}).`,
      );
    }
    if (errors.length > 0) {
      throw new Error(`${file}: console errors:\n  ${errors.join("\n  ")}`);
    }
    await page.screenshot({ path: path.join(OUT_DIR, file), fullPage: true });
    console.log(`saved ${file}`);
  } finally {
    await context.close();
  }
}

const tokens = {
  alice: await devToken("alice"),
  bob: await devToken("bob"),
};
const sessions = {
  alice: sessionOf(tokens.alice),
  bob: sessionOf(tokens.bob),
};
const succeededId = await seed(tokens.alice);
await mkdir(OUT_DIR, { recursive: true });

const browser = await launch();
let count = 0;
try {
  for (const target of pages(succeededId)) {
    for (const viewport of WIDTHS) {
      for (const theme of THEMES) {
        await shoot(browser, sessions[target.user], target, viewport, theme);
        count += 1;
      }
    }
  }
} finally {
  await browser.close();
}
console.log(`${count} screenshots in ${OUT_DIR}`);
