// lib/bff.test.ts — PORTAL-01 token-forwarding unit spec.
//
// Proves bffFetch forwards EXACTLY the token passed to it as `Authorization: Bearer <token>`,
// sets `cache: "no-store"`, and never injects a tenant id / X-Tenant-ID header. Drives a stub
// fetch that records the request the helper made.
import { describe, it, expect, beforeEach, afterEach, vi } from "vitest";

// CUSTOMER_BFF_URL must exist before lib/bff.ts is imported (it reads it at module load).
const BFF_URL = "http://bff.test";
process.env.CUSTOMER_BFF_URL = BFF_URL;

// Import after the env is set.
const { bffFetch } = await import("./bff");

type CapturedRequest = {
  url: string;
  init: RequestInit;
};

let captured: CapturedRequest[];

beforeEach(() => {
  captured = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      captured.push({ url, init });
      return new Response(JSON.stringify({ ok: true }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }),
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
});

function headerValue(init: RequestInit, name: string): string | undefined {
  const h = init.headers as Record<string, string> | undefined;
  if (!h) return undefined;
  // headers is a plain object in our helper
  return h[name];
}

describe("bffFetch token forwarding (PORTAL-01)", () => {
  it("forwards exactly the passed token as Authorization: Bearer <token>", async () => {
    await bffFetch("/vehicles/locations", { token: "user-token-abc" });

    expect(captured).toHaveLength(1);
    expect(headerValue(captured[0].init, "Authorization")).toBe(
      "Bearer user-token-abc",
    );
  });

  it("forwards a different token verbatim (never a fixed/module token)", async () => {
    await bffFetch("/vehicles/locations", { token: "another-user-token-xyz" });

    expect(headerValue(captured[0].init, "Authorization")).toBe(
      "Bearer another-user-token-xyz",
    );
  });

  it("sets cache: no-store on every request", async () => {
    await bffFetch("/vehicles/locations", { token: "t" });
    expect(captured[0].init.cache).toBe("no-store");
  });

  it("never injects a tenant id / X-Tenant-ID header", async () => {
    await bffFetch("/vehicles/locations", { token: "t" });
    const h = captured[0].init.headers as Record<string, string>;
    const keys = Object.keys(h).map((k) => k.toLowerCase());
    expect(keys).not.toContain("x-tenant-id");
    expect(keys).not.toContain("tenant-id");
    // and the URL carries no tenant query param injected by the portal
    expect(captured[0].url).not.toMatch(/tenant/i);
  });

  it("targets CUSTOMER_BFF_URL + path", async () => {
    await bffFetch("/vehicles/locations", { token: "t" });
    expect(captured[0].url).toBe(`${BFF_URL}/vehicles/locations`);
  });

  it("throws a BffFetchError carrying the {error,code,fields} envelope on !ok", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        new Response(
          JSON.stringify({
            error: "validation failed",
            code: "invalid",
            fields: { name: "required" },
          }),
          { status: 400, headers: { "Content-Type": "application/json" } },
        ),
      ),
    );

    await expect(
      bffFetch("/alerts", { token: "t", method: "POST", body: {} }),
    ).rejects.toMatchObject({
      status: 400,
      bff: { error: "validation failed", code: "invalid", fields: { name: "required" } },
    });
  });
});
