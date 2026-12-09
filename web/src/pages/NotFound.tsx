import { Link } from "react-router";

import { usePageTitle } from "../lib/usePageTitle";

export function NotFound() {
  usePageTitle("Page not found");

  return (
    <section className="page">
      <h1>Not found</h1>
      <p className="lead">Page not found.</p>
      <p>
        <Link to="/catalog">Go to the catalog</Link>
      </p>
    </section>
  );
}
