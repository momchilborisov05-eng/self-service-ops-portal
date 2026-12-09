import { useEffect } from "react";

const APP_NAME = "Northwind Ops Portal";

/** Sets the browser tab title to "<page> · Northwind Ops Portal". */
export function usePageTitle(page: string): void {
  useEffect(() => {
    document.title = `${page} · ${APP_NAME}`;
  }, [page]);
}
