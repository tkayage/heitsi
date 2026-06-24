// lib/actions/devices.test.ts — ADMIN-03 device-bind write-contract spec (MGMT-04).
//
// Proves registerDevice / bindDevice / unbindDevice call the EXACT Phase-7 path/method/body and
// forward the user's access token — the device serial register + bind that makes a real MC105 appear
// in tracking. Mocks bffFetch + auth(); asserts no module-scoped token leaks (the per-call token).
import { describe, it, expect, beforeEach, vi } from "vitest";

process.env.ADMIN_BFF_URL = "http://bff.test";

const FIXED_TOKEN = "user-access-token-789";

type BffOpts = { token: string; method?: string; body?: unknown };
const bffFetch = vi.fn<(path: string, opts: BffOpts) => Promise<unknown>>(
  async () => ({ id: "dev-1" }),
);
vi.mock("@/lib/bff", () => ({
  bffFetch: (path: string, opts: BffOpts) => bffFetch(path, opts),
}));

const auth = vi.fn(async () => ({ accessToken: FIXED_TOKEN }));
vi.mock("@/lib/auth", () => ({
  auth: () => auth(),
}));

vi.mock("next/cache", () => ({ revalidatePath: vi.fn() }));

const { registerDevice, bindDevice, unbindDevice, deactivateDevice } = await import("./devices");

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
  bffFetch.mockResolvedValue({ id: "dev-1" });
  auth.mockClear();
});

describe("registerDevice (ADMIN-03 / MGMT-04 register-by-serial contract)", () => {
  it("POSTs /admin/devices with {serial}, forwards the user token, returns the new id", async () => {
    const res = await registerDevice(fd({ serial: "MC105-ABC-001" }));
    expect(res).toEqual({ ok: true, id: "dev-1" });

    const { path, opts } = lastCall();
    expect(path).toBe("/admin/devices");
    expect(opts.method).toBe("POST");
    expect(opts.body).toEqual({ serial: "MC105-ABC-001" });
    expect(opts.token).toBe(FIXED_TOKEN);
  });

  it("includes target_tenant_id in the body when an operator targets a tenant", async () => {
    await registerDevice(fd({ serial: "MC105-XYZ-002", target_tenant_id: "11111111-1111-4111-8111-111111111111" }));
    const { opts } = lastCall();
    expect(opts.body).toEqual({ serial: "MC105-XYZ-002", target_tenant_id: "11111111-1111-4111-8111-111111111111" });
  });

  it("surfaces the BFF conflict envelope when the serial is already registered (409)", async () => {
    bffFetch.mockRejectedValueOnce(
      Object.assign(new Error("serial already registered"), {
        status: 409,
        bff: { error: "serial already registered" },
      }),
    );
    const res = await registerDevice(fd({ serial: "dupe" }));
    expect(res).toEqual({ ok: false, error: "serial already registered", code: undefined, fields: undefined });
  });
});

describe("bindDevice (ADMIN-03 / MGMT-04 bind contract — the MC105→tracking link)", () => {
  it("POSTs /admin/devices/{id}/bind with {vehicle_id} and the user token", async () => {
    await bindDevice(fd({ id: "dev-1", vehicle_id: "veh-9" }));
    const { path, opts } = lastCall();
    expect(path).toBe("/admin/devices/dev-1/bind");
    expect(opts.method).toBe("POST");
    expect(opts.body).toEqual({ vehicle_id: "veh-9" });
    expect(opts.token).toBe(FIXED_TOKEN);
  });

  it("rides the operator override on the query string", async () => {
    await bindDevice(fd({ id: "dev-1", vehicle_id: "veh-9", target_tenant_id: "11111111-1111-4111-8111-111111111111" }));
    const { path } = lastCall();
    expect(path).toBe("/admin/devices/dev-1/bind?target_tenant_id=11111111-1111-4111-8111-111111111111");
  });

  it("surfaces the bind-conflict envelope (serial already bound → 409)", async () => {
    bffFetch.mockRejectedValueOnce(
      Object.assign(new Error("conflict"), {
        status: 409,
        bff: { error: "That serial is already bound to a vehicle.", code: "bind_conflict" },
      }),
    );
    const res = await bindDevice(fd({ id: "dev-1", vehicle_id: "veh-9" }));
    expect(res).toEqual({
      ok: false,
      error: "That serial is already bound to a vehicle.",
      code: "bind_conflict",
      fields: undefined,
    });
  });
});

describe("unbindDevice (ADMIN-03 / MGMT-04 unbind contract)", () => {
  it("POSTs /admin/devices/{id}/unbind with NO body and the user token", async () => {
    await unbindDevice(fd({ id: "dev-1" }));
    const { path, opts } = lastCall();
    expect(path).toBe("/admin/devices/dev-1/unbind");
    expect(opts.method).toBe("POST");
    expect(opts.body).toBeUndefined();
    expect(opts.token).toBe(FIXED_TOKEN);
  });

  it("rides the operator override on the query string", async () => {
    await unbindDevice(fd({ id: "dev-1", target_tenant_id: "11111111-1111-4111-8111-111111111111" }));
    const { path } = lastCall();
    expect(path).toBe("/admin/devices/dev-1/unbind?target_tenant_id=11111111-1111-4111-8111-111111111111");
  });
});

describe("deactivateDevice (ADMIN-03 / MGMT-04 soft-deactivate contract)", () => {
  it("POSTs /admin/devices/{id}/deactivate with NO body and the user token", async () => {
    await deactivateDevice(fd({ id: "dev-1" }));
    const { path, opts } = lastCall();
    expect(path).toBe("/admin/devices/dev-1/deactivate");
    expect(opts.method).toBe("POST");
    expect(opts.body).toBeUndefined();
    expect(opts.token).toBe(FIXED_TOKEN);
  });
});
