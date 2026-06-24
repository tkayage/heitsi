// lib/actions/subscriptions.test.ts — ADMIN-04 subscription write-contract spec (MGMT-05).
//
// Proves assignSubscription POSTs the EXACT /admin/subscriptions path with the {plan_code} body and
// forwards the user's access token — and ONLY that. The portal never writes the read model: the BFF
// owns the source write + CDC outbox emit (T-08-20). Mocks bffFetch + auth().
import { describe, it, expect, beforeEach, vi } from "vitest";

process.env.ADMIN_BFF_URL = "http://bff.test";

const FIXED_TOKEN = "user-access-token-321";

type BffOpts = { token: string; method?: string; body?: unknown };
const bffFetch = vi.fn<(path: string, opts: BffOpts) => Promise<unknown>>(
  async () => ({ id: "sub-1", plan_code: "pro", status: "active" }),
);
vi.mock("@/lib/bff", () => ({
  bffFetch: (path: string, opts: BffOpts) => bffFetch(path, opts),
}));

const auth = vi.fn(async () => ({ accessToken: FIXED_TOKEN }));
vi.mock("@/lib/auth", () => ({
  auth: () => auth(),
}));

vi.mock("next/cache", () => ({ revalidatePath: vi.fn() }));

const { assignSubscription } = await import("./subscriptions");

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
  bffFetch.mockResolvedValue({ id: "sub-1", plan_code: "pro", status: "active" });
  auth.mockClear();
});

describe("assignSubscription (ADMIN-04 / MGMT-05 write contract)", () => {
  it("POSTs ONLY /admin/subscriptions with {plan_code} and forwards the user token", async () => {
    const res = await assignSubscription(fd({ plan_code: "pro" }));
    expect(res).toEqual({ ok: true });

    // Exactly one BFF call, to the write endpoint — no read-model write from the portal.
    expect(bffFetch.mock.calls).toHaveLength(1);
    const { path, opts } = lastCall();
    expect(path).toBe("/admin/subscriptions");
    expect(opts.method).toBe("POST");
    expect(opts.body).toEqual({ plan_code: "pro" });
    expect(opts.token).toBe(FIXED_TOKEN);
  });

  it("includes target_tenant_id in the body when an operator targets a tenant", async () => {
    await assignSubscription(fd({ plan_code: "enterprise", target_tenant_id: "11111111-1111-4111-8111-111111111111" }));
    const { opts } = lastCall();
    expect(opts.body).toEqual({ plan_code: "enterprise", target_tenant_id: "11111111-1111-4111-8111-111111111111" });
  });

  it("never writes the read model — the only call is the POST to /admin/subscriptions", async () => {
    await assignSubscription(fd({ plan_code: "basic" }));
    for (const call of bffFetch.mock.calls) {
      expect(call[0]).toBe("/admin/subscriptions");
      expect(call[1].method).toBe("POST");
    }
  });

  it("surfaces the BFF {fields} envelope for an unknown plan_code (400)", async () => {
    bffFetch.mockRejectedValueOnce(
      Object.assign(new Error("validation failed"), {
        status: 400,
        bff: { error: "validation failed", fields: { plan_code: "required and must be a known plan" } },
      }),
    );
    const res = await assignSubscription(fd({ plan_code: "gold" }));
    expect(res).toEqual({
      ok: false,
      error: "validation failed",
      code: undefined,
      fields: { plan_code: "required and must be a known plan" },
    });
  });
});
