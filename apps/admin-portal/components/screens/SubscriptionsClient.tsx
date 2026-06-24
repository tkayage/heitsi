"use client";

// components/screens/SubscriptionsClient.tsx — Subscriptions screen (ADMIN-04 / MGMT-05).
//
// READ SOURCE (verified): there is intentionally NO GET /admin/subscriptions endpoint (08-01 scoped
// it out). The RSC page reads GET /entitlements (read_model.tenant_subscription JOIN subscription_plan
// — resolved plan/tier + feature flags + limits) as the ACCEPTED display source. This screen renders
// the current plan (display_name/plan_code/status) + the resolved entitlement .badges + limits.
// WRITE path stays POST /admin/subscriptions via the assignSubscription Server Action — the portal
// NEVER writes the read model (T-08-20); the BFF owns the source write + CDC outbox emit.
//
// DESCOPE NOTE (ADMIN-04, see SUMMARY): /entitlements returns the resolved entitlements for the
// CALLER's tenant only (FORCE RLS, no tenant arg). It does not enumerate available plans or a
// cross-tenant subscription list. The assign-plan modal therefore offers the fixed server-side plan
// vocabulary (basic/pro/enterprise — admin_subscription_handler.go allowedSubscriptionPlanCodes);
// this matches what the BFF accepts and avoids inventing a plan-catalog endpoint out of phase scope.
import { useState, useTransition } from "react";
import { Badge, Btn, Ico, Modal, ToastProvider, useToast } from "@heitsi/ui";
import { assignSubscription } from "@/lib/actions/subscriptions";

/** Mirrors subscription.Entitlements (services/device-gateway/subscription/service.go). */
export interface Entitlements {
  plan_code: string;
  display_name: string;
  status: string;
  gps_tracking: boolean;
  ai_alerts: boolean;
  notifications: boolean;
  video: boolean;
  api_access: boolean;
  max_vehicles: number | null;
  max_devices: number | null;
  retention_days: number | null;
  notification_volume_limit: number | null;
  notification_volume_window: string;
}

/** The fixed assignable plan vocabulary (admin_subscription_handler.go allowedSubscriptionPlanCodes). */
const PLAN_CODES = ["basic", "pro", "enterprise"] as const;

const FEATURE_LABELS: { key: keyof Entitlements; label: string }[] = [
  { key: "gps_tracking", label: "GPS tracking" },
  { key: "ai_alerts", label: "AI alerts" },
  { key: "notifications", label: "Notifications" },
  { key: "video", label: "Video" },
  { key: "api_access", label: "API access" },
];

function planStatusVariant(status: string): "ok" | "warn" | "crit" {
  if (status === "active") return "ok";
  if (status === "suspended" || status === "cancelled") return "crit";
  return "warn";
}

function limitText(v: number | null): string {
  return v == null ? "Unlimited" : String(v);
}

function SubscriptionsScreen({ entitlements }: { entitlements: Entitlements | null }) {
  const { toast } = useToast();
  const [pending, startTransition] = useTransition();

  const [assignOpen, setAssignOpen] = useState(false);
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState<string | null>(null);

  // A tenant with no active subscription returns an empty-entitlements 200 (plan_code === "").
  const hasPlan = entitlements != null && entitlements.plan_code !== "";

  function submitAssign(e: React.FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setFieldErrors({});
    setFormError(null);
    const fd = new FormData(e.currentTarget);
    startTransition(async () => {
      const res = await assignSubscription(fd);
      if (res.ok) {
        toast("Plan updated", { variant: "accent" });
        setAssignOpen(false);
      } else {
        setFormError(res.error || "Couldn't assign the plan.");
        setFieldErrors(res.fields ?? {});
      }
    });
  }

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16, position: "relative" }}>
      <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 12 }}>
        <div>
          <h2 className="h2" style={{ margin: 0 }}>Subscription</h2>
          <p className="t3" style={{ margin: "4px 0 0" }}>
            The tenant&apos;s assigned plan and resolved entitlements.
          </p>
        </div>
        <Btn variant="pri" onClick={() => { setFieldErrors({}); setFormError(null); setAssignOpen(true); }}>
          <Ico name="card" size={16} /> Assign plan
        </Btn>
      </div>

      {!hasPlan ? (
        <div className="card" style={{ textAlign: "center", padding: 48 }}>
          <h2 className="h2">No plan assigned</h2>
          <p className="t3" style={{ maxWidth: 380, margin: "8px auto 16px" }}>
            Assign a subscription plan to enable this tenant&apos;s entitlements.
          </p>
          <Btn variant="pri" onClick={() => setAssignOpen(true)}>
            <Ico name="card" size={16} /> Assign plan
          </Btn>
        </div>
      ) : (
        <>
          {/* Current plan card */}
          <div className="card" style={{ padding: 20, display: "flex", flexDirection: "column", gap: 16 }}>
            <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 12 }}>
              <div>
                <div className="t3" style={{ textTransform: "uppercase", letterSpacing: ".06em", fontSize: 11 }}>
                  Current plan
                </div>
                <div style={{ display: "flex", alignItems: "center", gap: 10, marginTop: 4 }}>
                  <span className="h2" style={{ fontSize: 18 }}>{entitlements!.display_name}</span>
                  <span className="mono t3">({entitlements!.plan_code})</span>
                </div>
              </div>
              <Badge variant={planStatusVariant(entitlements!.status)}>{entitlements!.status}</Badge>
            </div>

            {/* Entitlement feature badges */}
            <div>
              <div className="flabel">Entitlements</div>
              <div style={{ display: "flex", flexWrap: "wrap", gap: 8 }}>
                {FEATURE_LABELS.map((f) => {
                  const on = Boolean(entitlements![f.key]);
                  return (
                    <Badge key={String(f.key)} variant={on ? "teal" : "outline"}>
                      {on ? <Ico name="check" size={13} /> : <Ico name="x" size={13} />} {f.label}
                    </Badge>
                  );
                })}
              </div>
            </div>
          </div>

          {/* Limits table */}
          <div className="card" style={{ padding: 0 }}>
            <table className="table">
              <thead>
                <tr>
                  <th>Limit</th>
                  <th>Value</th>
                </tr>
              </thead>
              <tbody>
                <tr>
                  <td>Max vehicles</td>
                  <td className="mono">{limitText(entitlements!.max_vehicles)}</td>
                </tr>
                <tr>
                  <td>Max devices</td>
                  <td className="mono">{limitText(entitlements!.max_devices)}</td>
                </tr>
                <tr>
                  <td>Retention (days)</td>
                  <td className="mono">{limitText(entitlements!.retention_days)}</td>
                </tr>
                <tr>
                  <td>Notification volume</td>
                  <td className="mono">
                    {limitText(entitlements!.notification_volume_limit)}
                    {entitlements!.notification_volume_window
                      ? ` / ${entitlements!.notification_volume_window}`
                      : ""}
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </>
      )}

      {/* Assign-plan modal */}
      <Modal
        open={assignOpen}
        onClose={() => setAssignOpen(false)}
        title="Assign plan"
        icon={<Ico name="card" size={18} />}
        footer={
          <>
            <Btn onClick={() => setAssignOpen(false)}>Cancel</Btn>
            <Btn variant="pri" type="submit" form="assign-plan-form" disabled={pending}>
              {pending ? "Assigning…" : "Assign plan"}
            </Btn>
          </>
        }
      >
        <form id="assign-plan-form" onSubmit={submitAssign}>
          {formError ? <p className="fhint" style={{ color: "var(--crit)" }}>{formError}</p> : null}
          <div className="field">
            <label className="flabel">
              Plan <span className="req">*</span>
            </label>
            <select
              className="tin"
              name="plan_code"
              required
              defaultValue={hasPlan ? entitlements!.plan_code : ""}
            >
              <option value="" disabled>
                Select a plan…
              </option>
              {PLAN_CODES.map((code) => (
                <option key={code} value={code}>
                  {code}
                </option>
              ))}
            </select>
            {fieldErrors.plan_code ? (
              <p className="fhint" style={{ color: "var(--crit)" }}>{fieldErrors.plan_code}</p>
            ) : null}
          </div>
        </form>
      </Modal>
    </div>
  );
}

/** SubscriptionsClient — wraps the screen in the ToastProvider; RSC passes the entitlements read. */
export function SubscriptionsClient({ entitlements }: { entitlements: Entitlements | null }) {
  return (
    <ToastProvider>
      <SubscriptionsScreen entitlements={entitlements} />
    </ToastProvider>
  );
}
