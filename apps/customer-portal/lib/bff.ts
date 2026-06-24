// lib/bff.ts — THE request-scoped chokepoint every read (RSC) and write (Server Action)
// passes through to talk to customer-bff. PORTAL-01 security spine.
//
// Hard rules (08-RESEARCH.md Pattern 2 + Pitfalls 1–4):
//   - The token is ALWAYS a function ARGUMENT, never a module variable.
//   - The ONLY module-level value is the static CUSTOMER_BFF_URL string (no request data).
//   - There is NO module-scoped authed client / axios instance / mutable Authorization header.
//   - Every fetch forwards the USER's access token as `Authorization: Bearer ${opts.token}`
//     (never a service/god-mode token — T-09-10).
//   - Every fetch sets `cache: "no-store"` so a tenant-A response is never served to tenant-B
//     (Pitfall 4 / T-09-09).
//   - The portal NEVER sets a tenant id / X-Tenant-ID header — tenant is derived only from the
//     signed claim by customer-bff (Pitfall 2).
//
// Because bffFetch holds zero module request state, there is no shared mutable surface that can
// leak across concurrent SSR requests regardless of transport (RSC / Server Action / route handler).

// Server-only env (NO NEXT_PUBLIC_ prefix — T-09-11). A static string, not request data.
const BFF = process.env.CUSTOMER_BFF_URL!;

/** The structured error envelope customer-bff returns on !ok (UI-SPEC error contract). */
export type BffError = {
  error: string;
  code?: string;
  fields?: Record<string, string>;
};

/** An Error carrying the parsed `{error, code, fields}` envelope + the HTTP status. */
export type BffFetchError = Error & { status: number; bff?: BffError };

async function toBffError(res: Response): Promise<BffFetchError> {
  let body: BffError | undefined;
  try {
    body = (await res.json()) as BffError;
  } catch {
    // non-JSON error body — fall back to the status line
  }
  const e = new Error(body?.error ?? `BFF ${res.status}`) as BffFetchError;
  e.status = res.status;
  e.bff = body;
  return e;
}

export interface BffFetchOptions {
  /** The logged-in user's Zitadel access token, resolved per-request via auth(). */
  token: string;
  method?: string;
  body?: unknown;
}

/**
 * Request-scoped fetch to customer-bff. The caller resolves `token` per request via auth()
 * and passes it explicitly — bffFetch never reads it from module scope.
 */
export async function bffFetch<T>(
  path: string,
  opts: BffFetchOptions,
): Promise<T> {
  const res = await fetch(`${BFF}${path}`, {
    method: opts.method ?? "GET",
    headers: {
      Authorization: `Bearer ${opts.token}`, // the USER's token — never a service token
      "Content-Type": "application/json",
    },
    body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined,
    cache: "no-store", // never cache tenant-scoped responses
  });

  if (!res.ok) throw await toBffError(res);

  // 204 No Content / empty body → resolve to undefined.
  if (res.status === 204) return undefined as T;
  return (await res.json()) as T;
}
