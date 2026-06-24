"use client";

// components/screens/OnboardClient.tsx — Device Onboarding stepper (ADMIN-03 / MGMT-04).
//
// THE link that makes a real MC105 appear in tracking: a two-step stepper —
//   Step 1 (serial entry, .tin.mono) → registerDevice action → carries the new device id forward
//   Step 2 (pick a vehicle) → bindDevice action ("Bind device" final CTA) with bind-conflict handling
//
// Composes the kit (Btn, Badge, Toast) + the canonical .tabs/.progress/.field classes from
// hifi-styles.css. Both mutations are Server Actions to the Phase-7 /admin/devices* API — no direct
// read-model writes (T-08-20). The token is resolved per-request inside each action (T-08-19).
import { useState, useTransition } from "react";
import { Badge, Btn, Ico, ToastProvider, useToast } from "@heitsi/ui";
import { registerDevice, bindDevice } from "@/lib/actions/devices";

export interface VehicleOption {
  id: string;
  plate: string | null;
}

type Step = 1 | 2 | 3;

function OnboardStepper({ vehicles }: { vehicles: VehicleOption[] }) {
  const { toast } = useToast();
  const [pending, startTransition] = useTransition();

  const [step, setStep] = useState<Step>(1);
  const [serial, setSerial] = useState("");
  const [deviceId, setDeviceId] = useState<string | null>(null);
  const [boundVehicle, setBoundVehicle] = useState<string | null>(null);
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState<string | null>(null);

  function resetErrors() {
    setFieldErrors({});
    setFormError(null);
  }

  function submitRegister(e: React.FormEvent<HTMLFormElement>) {
    e.preventDefault();
    resetErrors();
    const fd = new FormData(e.currentTarget);
    startTransition(async () => {
      const res = await registerDevice(fd);
      if (res.ok) {
        setDeviceId(res.id);
        toast("Device registered", { variant: "ok" });
        setStep(2);
      } else {
        setFormError(res.error || "Couldn't register — check the serial.");
        setFieldErrors(res.fields ?? {});
      }
    });
  }

  function submitBind(e: React.FormEvent<HTMLFormElement>) {
    e.preventDefault();
    resetErrors();
    const fd = new FormData(e.currentTarget);
    if (deviceId) fd.set("id", deviceId);
    const vehicleId = String(fd.get("vehicle_id") ?? "");
    startTransition(async () => {
      const res = await bindDevice(fd);
      if (res.ok) {
        setBoundVehicle(vehicles.find((v) => v.id === vehicleId)?.plate ?? vehicleId);
        toast("Device bound", { variant: "ok" });
        setStep(3);
      } else {
        // bind-conflict copy surfaces here (serial already bound → 409)
        setFormError(res.error || "That serial is already bound to a vehicle. Unbind it first, or register a different device.");
        setFieldErrors(res.fields ?? {});
      }
    });
  }

  const progressPct = step === 1 ? 33 : step === 2 ? 66 : 100;

  return (
    <div className="card" style={{ maxWidth: 560, padding: 24, display: "flex", flexDirection: "column", gap: 20 }}>
      {/* Stepper header */}
      <div style={{ display: "flex", flexDirection: "column", gap: 12 }}>
        <div className="tabs">
          <span className={step === 1 ? "tab on" : "tab"}>1. Serial</span>
          <span className={step === 2 ? "tab on" : "tab"}>2. Bind</span>
          <span className={step === 3 ? "tab on" : "tab"}>3. Done</span>
        </div>
        <div className="progress">
          <i style={{ width: `${progressPct}%` }} />
        </div>
      </div>

      {step === 1 ? (
        <form onSubmit={submitRegister} style={{ display: "flex", flexDirection: "column", gap: 16 }}>
          <div>
            <h2 className="h2">Register the device</h2>
            <p className="t3" style={{ margin: "6px 0 0" }}>
              Enter the MC105 serial. Registration is idempotent on the globally-unique serial.
            </p>
          </div>
          {formError ? <p className="fhint" style={{ color: "var(--crit)" }}>{formError}</p> : null}
          <div className="field">
            <label className="flabel">
              Serial <span className="req">*</span>
            </label>
            <input
              className="tin mono"
              name="serial"
              required
              autoFocus
              value={serial}
              onChange={(e) => setSerial(e.target.value)}
              placeholder="MC105 serial"
            />
            {fieldErrors.serial ? (
              <p className="fhint" style={{ color: "var(--crit)" }}>{fieldErrors.serial}</p>
            ) : null}
          </div>
          <div style={{ display: "flex", justifyContent: "flex-end" }}>
            <Btn variant="pri" type="submit" disabled={pending || serial.trim() === ""}>
              {pending ? "Registering…" : "Continue"}
            </Btn>
          </div>
        </form>
      ) : null}

      {step === 2 ? (
        <form onSubmit={submitBind} style={{ display: "flex", flexDirection: "column", gap: 16 }}>
          <div>
            <h2 className="h2">Bind to a vehicle</h2>
            <p className="t3" style={{ margin: "6px 0 0" }}>
              Serial <span className="mono">{serial}</span> registered. Bind it to a vehicle so its
              telemetry resolves to that vehicle in tracking.
            </p>
          </div>
          {formError ? <p className="fhint" style={{ color: "var(--crit)" }}>{formError}</p> : null}
          <div className="field">
            <label className="flabel">
              Vehicle <span className="req">*</span>
            </label>
            {vehicles.length === 0 ? (
              <p className="fhint">
                No vehicles available. Create a vehicle first, then return to bind this device.
              </p>
            ) : (
              <select className="tin" name="vehicle_id" required defaultValue="">
                <option value="" disabled>
                  Select a vehicle…
                </option>
                {vehicles.map((v) => (
                  <option key={v.id} value={v.id}>
                    {v.plate ?? v.id}
                  </option>
                ))}
              </select>
            )}
            {fieldErrors.vehicle_id ? (
              <p className="fhint" style={{ color: "var(--crit)" }}>{fieldErrors.vehicle_id}</p>
            ) : null}
          </div>
          <div style={{ display: "flex", justifyContent: "space-between", gap: 8 }}>
            <Btn onClick={() => { resetErrors(); setStep(1); }} type="button">
              Back
            </Btn>
            <Btn variant="pri" type="submit" disabled={pending || vehicles.length === 0}>
              {pending ? "Binding…" : "Bind device"}
            </Btn>
          </div>
        </form>
      ) : null}

      {step === 3 ? (
        <div style={{ display: "flex", flexDirection: "column", gap: 16, alignItems: "flex-start" }}>
          <Badge variant="ok">
            <Ico name="check" size={14} /> Onboarded
          </Badge>
          <div>
            <h2 className="h2">Device is live</h2>
            <p className="t3" style={{ margin: "6px 0 0" }}>
              Serial <span className="mono">{serial}</span> is bound to{" "}
              <strong>{boundVehicle}</strong>. Telemetry from this MC105 will now appear in tracking.
            </p>
          </div>
          <Btn
            variant="pri"
            onClick={() => {
              resetErrors();
              setSerial("");
              setDeviceId(null);
              setBoundVehicle(null);
              setStep(1);
            }}
          >
            <Ico name="plus" size={16} /> Onboard another
          </Btn>
        </div>
      ) : null}
    </div>
  );
}

/** OnboardClient — wraps the stepper in the ToastProvider; RSC passes the tenant's vehicles. */
export function OnboardClient({ vehicles }: { vehicles: VehicleOption[] }) {
  return (
    <ToastProvider>
      <OnboardStepper vehicles={vehicles} />
    </ToastProvider>
  );
}
