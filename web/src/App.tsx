import { Navigate, Route, Routes } from "react-router";

import { RequireAuth, RequireRole } from "./auth/RequireRole";
import { Layout } from "./components/Layout";
import { Approvals } from "./pages/Approvals";
import { Audit } from "./pages/Audit";
import { Callback } from "./pages/Callback";
import { Catalog } from "./pages/Catalog";
import { MyRequests } from "./pages/MyRequests";
import { NewRequest } from "./pages/NewRequest";
import { NotFound } from "./pages/NotFound";
import { RequestDetail } from "./pages/RequestDetail";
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
          <Route path="/requests" element={<MyRequests />} />
          <Route path="/requests/:id" element={<RequestDetail />} />

          <Route element={<RequireRole role="approver" />}>
            <Route path="/approvals" element={<Approvals />} />
          </Route>
          <Route element={<RequireRole role="admin" />}>
            <Route path="/audit" element={<Audit />} />
          </Route>

          <Route path="*" element={<NotFound />} />
        </Route>
      </Route>
    </Routes>
  );
}
