import { Navigate, Route, Routes } from "react-router";

import { RequireAuth, RequireRole } from "./auth/RequireRole";
import { Layout } from "./components/Layout";
import { Callback } from "./pages/Callback";
import { Catalog } from "./pages/Catalog";
import { NewRequest } from "./pages/NewRequest";
import { NotFound } from "./pages/NotFound";
import { Placeholder } from "./pages/Placeholder";
import { SignIn } from "./pages/SignIn";

/**
 * The route tree, without a router around it: main.tsx puts it in a browser
 * router and the tests in a memory router.
 */
export function App() {
  return (
    <Routes>
      <Route element={<Layout />}>
        <Route path="/signin" element={<SignIn />} />
        <Route path="/callback" element={<Callback />} />

        <Route element={<RequireAuth />}>
          <Route path="/" element={<Navigate to="/catalog" replace />} />
          <Route path="/catalog" element={<Catalog />} />
          <Route path="/new/:itemId" element={<NewRequest />} />
          <Route
            path="/requests"
            element={<Placeholder title="My requests" />}
          />
          <Route path="/requests/:id" element={<Placeholder title="Request" />} />

          <Route element={<RequireRole role="approver" />}>
            <Route
              path="/approvals"
              element={<Placeholder title="Approvals" />}
            />
          </Route>
          <Route element={<RequireRole role="admin" />}>
            <Route path="/audit" element={<Placeholder title="Audit log" />} />
          </Route>

          <Route path="*" element={<NotFound />} />
        </Route>
      </Route>
    </Routes>
  );
}
