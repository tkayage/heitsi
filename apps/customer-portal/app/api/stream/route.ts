// app/api/stream/route.ts — same-origin SSE proxy (SSE-01 browser path / T-09-14).
//
// EventSource cannot send an Authorization header, and putting the token in a URL/query string
// would leak it to BFF/proxy logs, browser history, and the Referer header. So the browser hits
// this same-origin route with NO headers; this server-side handler resolves the user's session
// per-request via auth() (the SAME server-only property bffFetch forwards), injects the user's
// Bearer (never a service/god-mode token — T-09-10), and pipes the customer-bff `/events` SSE
// stream straight back to the browser.
//
// Zero module-state contract (mirrors lib/bff.ts): the ONLY module-level value is the static
// CUSTOMER_BFF_URL string. The token is resolved per-request and never stored in module scope, so
// there is no shared mutable surface that can leak across concurrent streams (T-09-15).
import { auth } from "@/lib/auth";

// Long-lived streaming response — never statically rendered / cached.
export const dynamic = "force-dynamic";

// Server-only env (NO NEXT_PUBLIC_ prefix — T-09-11). A static string, not request data.
const BFF = process.env.CUSTOMER_BFF_URL!;

export async function GET(request: Request): Promise<Response> {
  // Per-request, server-only session resolution (identical structural property to bffFetch).
  const session = await auth();
  // A failed refresh (RefreshAccessTokenError) must NOT forward a stale token; treat like no token.
  if (!session || session.error || !session.accessToken) {
    return new Response("unauthorized", { status: 401 });
  }

  let upstream: Response;
  try {
    upstream = await fetch(`${BFF}/events`, {
      headers: {
        // The USER's token — never a service token. Forwarded server-side; never in the URL.
        Authorization: `Bearer ${session.accessToken}`,
        Accept: "text/event-stream",
      },
      cache: "no-store",
      // Abort the upstream fetch when the browser disconnects so the BFF SSE connection (and its
      // hub subscriber channel) is released promptly instead of leaking until heartbeat write-fail.
      signal: request.signal,
    });
  } catch {
    // Upstream unreachable — surface 502 so the browser EventSource onerror fires and the client
    // can fall back to interval polling (graceful degradation, SSE-01).
    return new Response("bad gateway", { status: 502 });
  }

  if (!upstream.ok || !upstream.body) {
    return new Response("bad gateway", { status: 502 });
  }

  // Pipe the upstream SSE ReadableStream straight through. No re-buffering, no transformation.
  return new Response(upstream.body, {
    status: 200,
    headers: {
      "Content-Type": "text/event-stream",
      "Cache-Control": "no-cache, no-transform",
      Connection: "keep-alive",
      // Defensive: disable proxy buffering (nginx) so frames are not batched.
      "X-Accel-Buffering": "no",
    },
  });
}
