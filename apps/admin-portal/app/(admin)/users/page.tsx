// app/(admin)/users/page.tsx — Users & Roles list (ADMIN-05 / MGMT-06), RSC read.
//
// Server Component: resolves the user's access token PER-REQUEST via auth() and fetches the
// Plan-08-01 read endpoint GET /admin/users through the lib/bff.ts chokepoint with the FORWARDED
// user token (ADMIN-06 / T-08-15). Rows pass to UsersClient, which owns the invite modal +
// inline role-change select — every WRITE goes through a Server Action to the Phase-7
// /admin/users* API.
import { redirect } from "next/navigation";
import { auth } from "@/lib/auth";
import { bffFetch } from "@/lib/bff";
import { UsersClient, type User } from "@/components/screens/UsersClient";

export const dynamic = "force-dynamic";

export default async function UsersPage() {
  const session = await auth();
  const token = session?.accessToken;
  if (!token) redirect("/api/auth/signin");

  const users = await bffFetch<User[]>("/admin/users", { token });

  return <UsersClient initialUsers={users} />;
}
