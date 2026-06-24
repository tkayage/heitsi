// app/(admin)/customers/page.tsx — Customers list (ADMIN-02 / MGMT-01), RSC read.
//
// Server Component: resolves the user's access token PER-REQUEST via auth() and fetches the
// Plan-08-01 read endpoint GET /admin/customers through the lib/bff.ts chokepoint with the
// FORWARDED user token (never a service/god-mode token — ADMIN-06 / T-08-15). The rows are
// passed to the CustomersClient, which owns the create modal / detail drawer / deactivate
// confirm — every WRITE goes through a Server Action to the Phase-7 /admin/customers* API.
import { bffFetch } from "@/lib/bff";
import { requireSessionToken } from "@/lib/auth-session";
import { CustomersClient, type Customer } from "@/components/screens/CustomersClient";

// Always render per-request (the read is tenant-scoped + cache:"no-store" at the chokepoint).
export const dynamic = "force-dynamic";

export default async function CustomersPage() {
  // Redirects on missing token OR a failed-refresh sentinel — never forwards a stale token (WR-03).
  const token = await requireSessionToken();

  // RSC read through the chokepoint with the forwarded user token.
  const customers = await bffFetch<Customer[]>("/admin/customers", { token });

  return <CustomersClient initialCustomers={customers} />;
}
