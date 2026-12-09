import { Component } from "react";
import type { ReactNode } from "react";

import { Alert } from "./Alert";

interface Props {
  children: ReactNode;
}

interface State {
  failed: boolean;
}

/**
 * Catches an error thrown while a page renders and shows a short message
 * instead of a blank screen. The layout around the page stays usable.
 */
export class ErrorBoundary extends Component<Props, State> {
  state: State = { failed: false };

  static getDerivedStateFromError(): State {
    return { failed: true };
  }

  render() {
    if (!this.state.failed) {
      return this.props.children;
    }
    return (
      <section className="page page-narrow">
        <div className="card">
          <h1>Something went wrong</h1>
          <Alert tone="danger">This page could not be shown.</Alert>
          <button
            type="button"
            className="btn btn-primary"
            onClick={() => {
              window.location.reload();
            }}
          >
            Reload
          </button>
        </div>
      </section>
    );
  }
}
