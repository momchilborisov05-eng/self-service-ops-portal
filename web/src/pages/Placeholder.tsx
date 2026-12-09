import { usePageTitle } from "../lib/usePageTitle";

/**
 * Stands in for a page that a later task builds (the catalog, the request
 * form, the lists, the audit log). Each use is replaced by its real page.
 */
export function Placeholder({ title }: { title: string }) {
  usePageTitle(title);

  return (
    <section className="page">
      <h1>{title}</h1>
      <p className="lead">This page is not built yet.</p>
    </section>
  );
}
