import { type QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  render,
  renderHook,
  type RenderHookResult,
  type RenderResult,
} from "@testing-library/react";
import { userEvent, type UserEvent } from "@testing-library/user-event";
import {
  type ReactElement,
  type ReactNode,
  StrictMode,
  useLayoutEffect,
} from "react";
import { MemoryRouter, useLocation } from "react-router";

import { PollIntervalContext } from "../api/hooks";
import { createQueryClient } from "../api/queryClient";
import { App } from "../App";
import { AuthProvider } from "../auth/AuthProvider";
import { SESSION_KEY, type Session } from "../auth/session";
import {
  type DemoUserFixture,
  sessionFor,
  type TokenOptions,
} from "./fixtures";

export interface RenderOptions {
  /** The first URL of the memory router. Default: "/". */
  route?: string;
  /** Sign this demo user in before the first render. */
  as?: DemoUserFixture;
  /** How often a request that is still moving is asked for again. */
  pollMs?: number;
}

/** What every render helper adds to Testing Library's own result. */
export interface TestContext {
  queryClient: QueryClient;
  /** The router's current pathname, search and hash. */
  location: () => string;
}

export interface AppRender extends RenderResult, TestContext {
  user: UserEvent;
}

export type HookRender<T> = RenderHookResult<T, unknown> & TestContext;

/** The app's query client, with retries that do not wait. */
export function createTestQueryClient(): QueryClient {
  const queryClient = createQueryClient();
  const defaults = queryClient.getDefaultOptions();
  queryClient.setDefaultOptions({
    ...defaults,
    queries: { ...defaults.queries, retryDelay: 0 },
  });
  return queryClient;
}

/**
 * Puts this user's session into sessionStorage, as a sign-in would. Call it
 * before rendering when the test needs the session or its token.
 */
export function storeSessionFor(
  user: DemoUserFixture,
  options?: TokenOptions,
): Session {
  const session = sessionFor(user, options);
  window.sessionStorage.setItem(SESSION_KEY, JSON.stringify(session));
  return session;
}

function LocationProbe({ onChange }: { onChange: (location: string) => void }) {
  const { pathname, search, hash } = useLocation();
  // A layout effect runs in the same commit as the page's DOM, so a test that
  // has just found the new page never reads the address of the old one.
  useLayoutEffect(() => {
    onChange(pathname + search + hash);
  }, [onChange, pathname, search, hash]);
  return null;
}

function setUp(options: RenderOptions) {
  if (options.as) {
    storeSessionFor(options.as);
  }
  const queryClient = createTestQueryClient();
  const route = options.route ?? "/";
  let current = route;
  const onChange = (location: string) => {
    current = location;
  };

  // The same providers as main.tsx, with a memory router for the browser one.
  function Wrapper({ children }: { children: ReactNode }) {
    const tree = (
      <StrictMode>
        <QueryClientProvider client={queryClient}>
          <AuthProvider>
            <MemoryRouter initialEntries={[route]}>
              <LocationProbe onChange={onChange} />
              {children}
            </MemoryRouter>
          </AuthProvider>
        </QueryClientProvider>
      </StrictMode>
    );
    return options.pollMs === undefined ? (
      tree
    ) : (
      <PollIntervalContext.Provider value={options.pollMs}>
        {tree}
      </PollIntervalContext.Provider>
    );
  }

  return { Wrapper, queryClient, location: () => current };
}

/** Renders `ui` inside the app's providers and a memory router. */
export function renderWithProviders(
  ui: ReactElement,
  options: RenderOptions = {},
): AppRender {
  const { Wrapper, ...context } = setUp(options);
  const user = userEvent.setup();
  const view: RenderResult = render(ui, { wrapper: Wrapper });
  return { ...view, ...context, user };
}

/** Renders the whole app (every route) at `options.route`. */
export function renderApp(options: RenderOptions = {}): AppRender {
  return renderWithProviders(<App />, options);
}

/** Renders a hook inside the app's providers and a memory router. */
export function renderHookWithProviders<T>(
  hook: () => T,
  options: RenderOptions = {},
): HookRender<T> {
  const { Wrapper, ...context } = setUp(options);
  return { ...renderHook(hook, { wrapper: Wrapper }), ...context };
}
