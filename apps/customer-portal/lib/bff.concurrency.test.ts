// lib/bff.concurrency.test.ts — PORTAL-01 two-tenant concurrent no-leak gate.
//
// This is the ACCEPTED automated gating proof for the no-cross-tenant-leak criterion under
// concurrent SSR (threat T-09-09). It fires two bffFetch calls with DIFFERENT tenants' tokens,
// interleaved via Promise.all, against a stub BFF that returns rows tagged by the Bearer it
// received. It asserts each result contains ONLY its own tenant's rows.
//
// Why this proves the property: the only request-scoped mutable surface in the data path is the
// token ARGUMENT. bffFetch holds zero module request state, so if a module-scoped token/tenant/
// authed-client variable were ever introduced, one concurrent call could overwrite the other's
// token and this test would observe crossed (or identical) tenant tags. The test drives the REAL
// bffFetch — only the network boundary (global fetch) is stubbed — so a leak is detectable.
//
// The true HTTP/Playwright concurrent-SSR variant (auth()→RSC lifecycle, incl. the SSE proxy) is
// deferred to the manual VALIDATION gate as belt-and-suspenders, NOT as this automated gating proof.
import { describe, it, expect, beforeEach, afterEach, vi } from "vitest";

const BFF_URL = "http://bff.test";
process.env.CUSTOMER_BFF_URL = BFF_URL;

const { bffFetch } = await import("./bff");

type Row = { id: string; tenant: string };

// Records, per call, the exact Bearer token the stub BFF saw.
let seenTokens: string[];

beforeEach(() => {
  seenTokens = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (_url: string, init: RequestInit) => {
      const auth = (init.headers as Record<string, string>)["Authorization"];
      const token = auth.replace(/^Bearer /, "");
      seenTokens.push(token);

      // Map the forwarded token → its tenant tag. A stub customer-bff that scopes rows by the
      // signed token (exactly what the real BFF does via the claim). The portal sends no tenant.
      const tenant = token === "tenant-A-token" ? "A" : "B";

      // Introduce an asymmetric async delay so the two calls genuinely interleave: if the helper
      // stored the token in module state, the slower call would read the faster call's token.
      const delayMs = tenant === "A" ? 25 : 5;
      await new Promise((r) => setTimeout(r, delayMs));

      const rows: Row[] = [
        { id: `${tenant}-1`, tenant },
        { id: `${tenant}-2`, tenant },
      ];
      return new Response(JSON.stringify(rows), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }),
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("two-tenant concurrent no-leak (PORTAL-01 gate)", () => {
  it("concurrent renders never cross tokens — A sees only A, B sees only B", async () => {
    const [a, b] = await Promise.all([
      bffFetch<Row[]>("/vehicles/locations", { token: "tenant-A-token" }),
      bffFetch<Row[]>("/vehicles/locations", { token: "tenant-B-token" }),
    ]);

    // Each result contains ONLY its own tenant's rows.
    expect(a.every((r) => r.tenant === "A")).toBe(true);
    expect(b.every((r) => r.tenant === "B")).toBe(true);

    // And the two calls forwarded two DISTINCT tokens (no module-state collapse to one).
    expect(new Set(seenTokens)).toEqual(
      new Set(["tenant-A-token", "tenant-B-token"]),
    );
    expect(seenTokens).toHaveLength(2);
  });

  it("stays disjoint under heavier interleaving (10 concurrent A/B calls)", async () => {
    const calls = Array.from({ length: 10 }, (_, i) => {
      const isA = i % 2 === 0;
      const token = isA ? "tenant-A-token" : "tenant-B-token";
      return bffFetch<Row[]>("/vehicles/locations", { token }).then((rows) => ({
        expected: isA ? "A" : "B",
        rows,
      }));
    });

    const results = await Promise.all(calls);
    for (const { expected, rows } of results) {
      expect(rows.every((r) => r.tenant === expected)).toBe(true);
    }
  });
});
