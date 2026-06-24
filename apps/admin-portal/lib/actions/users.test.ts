// lib/actions/users.test.ts — ADMIN-05 write-contract spec.
//
// Proves inviteUser + updateUserRole call the EXACT Phase-7 path/method/body and forward the
// user's access token. There is NO remove-user route in the Phase-7 write API, so no removeUser
// action exists to test (see users.ts header).
import { describe, it, expect, beforeEach, vi } from "vitest";

process.env.ADMIN_BFF_URL = "http://bff.test";

const FIXED_TOKEN = "user-access-token-456";

type BffOpts = { token: string; method?: string; body?: unknown };
const bffFetch = vi.fn<(path: string, opts: BffOpts) => Promise<unknown>>(
  async () => undefined,
);
vi.mock("@/lib/bff", () => ({
  bffFetch: (path: string, opts: BffOpts) => bffFetch(path, opts),
}));

const auth = vi.fn(async () => ({ accessToken: FIXED_TOKEN }));
vi.mock("@/lib/auth", () => ({
  auth: () => auth(),
}));

vi.mock("next/cache", () => ({ revalidatePath: vi.fn() }));

const { inviteUser, updateUserRole } = await import("./users");

function fd(obj: Record<string, string>): FormData {
  const f = new FormData();
  for (const [k, v] of Object.entries(obj)) f.set(k, v);
  return f;
}

function lastCall() {
  const call = bffFetch.mock.calls.at(-1)!;
  return { path: call[0], opts: call[1] };
}

beforeEach(() => {
  bffFetch.mockClear();
  auth.mockClear();
});

describe("inviteUser (ADMIN-05 write contract)", () => {
  it("POSTs /admin/users with {email, role} and forwards the user token", async () => {
    const res = await inviteUser(fd({ email: "ops@acme.test", role: "viewer" }));
    expect(res).toEqual({ ok: true });

    const { path, opts } = lastCall();
    expect(path).toBe("/admin/users");
    expect(opts.method).toBe("POST");
    expect(opts.body).toEqual({ email: "ops@acme.test", role: "viewer" });
    expect(opts.token).toBe(FIXED_TOKEN);
  });

  it("includes target_tenant_id in the body when an operator targets a tenant", async () => {
    await inviteUser(fd({ email: "a@b.test", role: "tenant-admin", target_tenant_id: "11111111-1111-4111-8111-111111111111" }));
    const { opts } = lastCall();
    expect(opts.body).toEqual({
      email: "a@b.test",
      role: "tenant-admin",
      target_tenant_id: "11111111-1111-4111-8111-111111111111",
    });
  });

  it("surfaces the BFF {error,code,fields} envelope for field-level errors", async () => {
    bffFetch.mockRejectedValueOnce(
      Object.assign(new Error("validation failed"), {
        status: 400,
        bff: { error: "validation failed", fields: { email: "required" } },
      }),
    );
    const res = await inviteUser(fd({ email: "", role: "viewer" }));
    expect(res).toEqual({
      ok: false,
      error: "validation failed",
      code: undefined,
      fields: { email: "required" },
    });
  });
});

describe("updateUserRole (ADMIN-05 write contract)", () => {
  it("PATCHes /admin/users/{id} with {role} and the user token", async () => {
    await updateUserRole(fd({ id: "user-1", role: "operator" }));
    const { path, opts } = lastCall();
    expect(path).toBe("/admin/users/user-1");
    expect(opts.method).toBe("PATCH");
    expect(opts.body).toEqual({ role: "operator" });
    expect(opts.token).toBe(FIXED_TOKEN);
  });

  it("rides the operator override on the query string", async () => {
    await updateUserRole(fd({ id: "user-1", role: "viewer", target_tenant_id: "11111111-1111-4111-8111-111111111111" }));
    const { path } = lastCall();
    expect(path).toBe("/admin/users/user-1?target_tenant_id=11111111-1111-4111-8111-111111111111");
  });
});
