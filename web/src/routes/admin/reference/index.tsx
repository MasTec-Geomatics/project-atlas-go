import { createFileRoute } from "@tanstack/react-router";

import { AdminSession } from "@/auth/AdminSession";
import { ReferenceAdminPage } from "@/pages/admin/ReferenceAdminPage";

export const Route = createFileRoute("/admin/reference/")({
  component: () => (
    <AdminSession>
      <ReferenceAdminPage />
    </AdminSession>
  ),
});
