import { createFileRoute } from "@tanstack/react-router";

import { AdminSession } from "@/auth/AdminSession";
import { AccessAdminPage } from "@/pages/admin/AccessAdminPage";

export const Route = createFileRoute("/admin/access")({
  component: () => (
    <AdminSession>
      <AccessAdminPage />
    </AdminSession>
  ),
});
