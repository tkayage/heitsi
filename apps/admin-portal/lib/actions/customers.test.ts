// lib/actions/customers.test.ts — ADMIN-02 write-contract spec.
//
// Proves each customer Server Action calls the EXACT Phase-7 path with the correct method +
// body, and that the user's access token (resolved per-request via auth()) is forwarded to
// bffFetch. bffFetch + auth() are mocked so the assertions are purely on the call the action
// makes — the write contract, not the network.
import { describe, it, expect, beforeEach, vi } from "vitest";

// Set the env bff.ts reads at import (kept consistent with the other specs).
process.env.ADMIN_BFF_URL = "http://bff.test";

const FIXED_TOKEN = "user-access-token-123";

// Mock the bffFetch chokepoint: record every call's path + options.
type BffOpts = { token: string; method?: string; body?: unknown };
const bffFetch = vi.fn<(path: string, opts: BffOpts) => Promise<unknown>>(
  async () => undefined,
);
vi.mock("@/lib/bff", () => ({
  bffFetch: (path: string, opts: BffOpts) => bffFetch(path, opts),
}));

// Mock auth() to a fixed session carrying the access token.
const auth = vi.fn(async () => ({ accessToken: FIXED_TOKEN }));
vi.mock("@/lib/auth", () => ({
  auth: () => auth(),
}));

// next/cache revalidatePath is a no-op in the test.
vi.mock("next/cache", () => ({ revalidatePath: vi.fn() }));

const { createCustomer, updateCustomer, deactivateCustomer } = await import("./customers");

/** Build a FormData from a plain object (mirrors the form the screen submits). */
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

describe("createCustomer (ADMIN-02 write contract)", () => {
  it("POSTs /admin/customers with {name} and forwards the user token", async () => {
    const res = await createCustomer(fd({ name: "Acme Logistics" }));
    expect(res).toEqual({ ok: true });

    const { path, opts } = lastCall();
    expect(path).toBe("/admin/customers");
    expect(opts.method).toBe("POST");
    expect(opts.body).toEqual({ name: "Acme Logistics" });
    expect(opts.token).toBe(FIXED_TOKEN);
  });

  it("includes target_tenant_id in the body when an operator targets a tenant", async () => {
    await createCustomer(fd({ name: "Beta Co", target_tenant_id: "11111111-1111-4111-8111-111111111111" }));
    const { opts } = lastCall();
    expect(opts.body).toEqual({ name: "Beta Co", target_tenant_id: "11111111-1111-4111-8111-111111111111" });
  });

  it("rejects a non-UUID target_tenant_id before forwarding (WR-05)", async () => {
    const res = await createCustomer(fd({ name: "Beta Co", target_tenant_id: "not-a-uuid" }));
    expect(res).toEqual({
      ok: false,
      error: "Invalid target tenant.",
      code: "invalid_target_tenant_id",
      fields: { target_tenant_id: "Must be a valid tenant UUID." },
    });
    // The malformed override must NOT be round-tripped to the BFF.
    expect(bffFetch).not.toHaveBeenCalled();
  });

  it("surfaces the BFF {error,code,fields} envelope for field-level errors", async () => {
    bffFetch.mockRejectedValueOnce(
      Object.assign(new Error("validation failed"), {
        status: 400,
        bff: { error: "validation failed", code: "invalid", fields: { name: "required" } },
      }),
    );
    const res = await createCustomer(fd({ name: "" }));
    expect(res).toEqual({
      ok: false,
      error: "validation failed",
      code: "invalid",
      fields: { name: "required" },
    });
  });
});

describe("updateCustomer (ADMIN-02 write contract)", () => {
  it("PATCHes /admin/customers/{id} with {name} and the user token", async () => {
    await updateCustomer(fd({ id: "cust-1", name: "Renamed" }));
    const { path, opts } = lastCall();
    expect(path).toBe("/admin/customers/cust-1");
    expect(opts.method).toBe("PATCH");
    expect(opts.body).toEqual({ name: "Renamed" });
    expect(opts.token).toBe(FIXED_TOKEN);
  });

  it("rides the operator override on the query string", async () => {
    await updateCustomer(fd({ id: "cust-1", name: "X", target_tenant_id: "11111111-1111-4111-8111-111111111111" }));
    const { path } = lastCall();
    expect(path).toBe("/admin/customers/cust-1?target_tenant_id=11111111-1111-4111-8111-111111111111");
  });
});

describe("deactivateCustomer (ADMIN-02 write contract)", () => {
  it("POSTs /admin/customers/{id}/deactivate with no body and the user token", async () => {
    await deactivateCustomer(fd({ id: "cust-1" }));
    const { path, opts } = lastCall();
    expect(path).toBe("/admin/customers/cust-1/deactivate");
    expect(opts.method).toBe("POST");
    expect(opts.body).toBeUndefined();
    expect(opts.token).toBe(FIXED_TOKEN);
  });
});
