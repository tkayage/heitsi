// lib/actions/alerts.test.ts — PORTAL-03 alert-ack write-contract spec.
//
// Proves acknowledgeAlert / acknowledgeAll call the EXACT customer-bff path/method and forward the
// logged-in user's access token — the ONLY write path in the customer portal (T-09-18). The bulk
// "Acknowledge all" iterates per-row POST /alerts/{id}/ack (the BFF exposes NO bulk-ack route — see
// routes.go mountAlertRoutes), so the test asserts one POST per open id. A bad id is rejected BEFORE
// any network call (T-09-19), and a BFF {error,code,fields} envelope surfaces as an ActionResult error.
import { describe, it, expect, beforeEach, vi } from "vitest";

process.env.CUSTOMER_BFF_URL = "http://bff.test";

const FIXED_TOKEN = "user-access-token-789";
const VALID_ID = "11111111-1111-4111-8111-111111111111";
const VALID_ID_2 = "22222222-2222-4222-8222-222222222222";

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

const { acknowledgeAlert, acknowledgeAll } = await import("./alerts");

function lastCall() {
  const call = bffFetch.mock.calls.at(-1)!;
  return { path: call[0], opts: call[1] };
}

beforeEach(() => {
  bffFetch.mockClear();
  bffFetch.mockResolvedValue(undefined);
  auth.mockClear();
});

describe("acknowledgeAlert (PORTAL-03 ack write-contract — the only customer write)", () => {
  it("POSTs /alerts/{id}/ack and forwards the user token", async () => {
    const res = await acknowledgeAlert(VALID_ID);
    expect(res).toEqual({ ok: true });

    const { path, opts } = lastCall();
    expect(path).toBe(`/alerts/${VALID_ID}/ack`);
    expect(opts.method).toBe("POST");
    expect(opts.token).toBe(FIXED_TOKEN);
  });

  it("rejects a non-UUID id BEFORE any network call (T-09-19)", async () => {
    const res = await acknowledgeAlert("not-a-uuid");
    expect(res.ok).toBe(false);
    expect(bffFetch).not.toHaveBeenCalled();
  });

  it("surfaces a BFF error envelope as an ActionResult error", async () => {
    bffFetch.mockRejectedValueOnce(
      Object.assign(new Error("alert not in 'new' state"), {
        status: 409,
        bff: { error: "alert not in 'new' state", code: "conflict" },
      }),
    );
    const res = await acknowledgeAlert(VALID_ID);
    expect(res).toEqual({
      ok: false,
      error: "alert not in 'new' state",
      code: "conflict",
      fields: undefined,
    });
  });
});

describe("acknowledgeAll (PORTAL-03 — per-row iteration, NO bulk route)", () => {
  it("calls POST /alerts/{id}/ack once per id with the forwarded token", async () => {
    const res = await acknowledgeAll([VALID_ID, VALID_ID_2]);
    expect(res).toEqual({ ok: true });

    expect(bffFetch).toHaveBeenCalledTimes(2);
    const paths = bffFetch.mock.calls.map((c) => c[0]);
    expect(paths).toEqual([`/alerts/${VALID_ID}/ack`, `/alerts/${VALID_ID_2}/ack`]);
    for (const call of bffFetch.mock.calls) {
      expect(call[1].method).toBe("POST");
      expect(call[1].token).toBe(FIXED_TOKEN);
    }
  });

  it("rejects the batch when ANY id is not a UUID, before any network call", async () => {
    const res = await acknowledgeAll([VALID_ID, "bad"]);
    expect(res.ok).toBe(false);
    expect(bffFetch).not.toHaveBeenCalled();
  });

  it("surfaces the first failing ack's error envelope", async () => {
    bffFetch
      .mockResolvedValueOnce(undefined)
      .mockRejectedValueOnce(
        Object.assign(new Error("not found"), {
          status: 404,
          bff: { error: "not found" },
        }),
      );
    const res = await acknowledgeAll([VALID_ID, VALID_ID_2]);
    expect(res).toEqual({ ok: false, error: "not found", code: undefined, fields: undefined });
  });

  it("is a no-op success when given no open ids", async () => {
    const res = await acknowledgeAll([]);
    expect(res).toEqual({ ok: true });
    expect(bffFetch).not.toHaveBeenCalled();
  });
});
