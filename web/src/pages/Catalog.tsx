import { Link } from "react-router";

import { useCatalog } from "../api/hooks";
import type { CatalogItem } from "../api/types";
import { Alert } from "../components/Alert";
import { SuggestBox } from "../components/SuggestBox";
import { approvalHint } from "../lib/approval";
import { usePageTitle } from "../lib/usePageTitle";

function ItemCard({ item }: { item: CatalogItem }) {
  return (
    <li className="card catalog-card">
      <h2 className="card-title">{item.title}</h2>
      <p>{item.description}</p>
      <p className="hint">{approvalHint(item)}</p>
      <Link
        className="btn btn-secondary catalog-start"
        to={`/new/${encodeURIComponent(item.id)}`}
      >
        Start<span className="visually-hidden">: {item.title}</span>
      </Link>
    </li>
  );
}

/** The service catalog: what an employee can ask for, and a box that suggests. */
export function Catalog() {
  usePageTitle("Catalog");
  const catalog = useCatalog();
  const items = catalog.data?.items;

  return (
    <section className="page">
      <h1>Catalog</h1>
      <p className="lead">
        Pick what you need, or describe it and get a suggestion.
      </p>

      {items === undefined && catalog.isError ? (
        <Alert tone="danger">
          <p>Could not load the catalog.</p>
          <button
            className="btn btn-secondary"
            type="button"
            onClick={() => {
              void catalog.refetch();
            }}
          >
            Retry
          </button>
        </Alert>
      ) : items === undefined ? (
        <div className="catalog-grid" aria-busy="true">
          <p className="visually-hidden">Loading the catalog…</p>
          <div className="skeleton catalog-skeleton" />
          <div className="skeleton catalog-skeleton" />
          <div className="skeleton catalog-skeleton" />
          <div className="skeleton catalog-skeleton" />
        </div>
      ) : items.length === 0 ? (
        <p>No catalog items yet.</p>
      ) : (
        <>
          <SuggestBox items={items} />
          <ul className="catalog-grid" aria-label="Catalog items">
            {items.map((item) => (
              <ItemCard key={item.id} item={item} />
            ))}
          </ul>
        </>
      )}
    </section>
  );
}
