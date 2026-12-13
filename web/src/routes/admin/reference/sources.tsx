import { createFileRoute } from "@tanstack/react-router";

import { AdminSession } from "@/auth/AdminSession";
import { ReferenceSourcesPage } from "@/pages/admin/ReferenceSourcesPage";

export const Route = createFileRoute("/admin/reference/sources")({
  component: () => (
    <AdminSession>
      <ReferenceSourcesPage />
    </AdminSession>
  ),
});
