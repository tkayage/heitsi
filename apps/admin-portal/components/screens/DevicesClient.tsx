"use client";

// components/screens/DevicesClient.tsx — Devices screen client shell (ADMIN-03 / MGMT-04).
//
// Composes the shared @heitsi/ui kit (Table, Btn, Modal, Drawer, Badge, Toast). Serials render in
// the .mono font. Server-fed device rows + the tenant's vehicles (for the bind target) + a client
// filter; "Register device" opens a register Modal, a row click opens the bind/unbind Drawer. Every
// mutation calls a Server Action (registerDevice / bindDevice / unbindDevice / deactivateDevice) —
// no direct read-model writes (T-08-20). The bind-conflict copy surfaces from the BFF envelope when
// a serial is already bound (409).
import { useMemo, useState, useTransition } from "react";
import {
  Badge,
  Btn,
  Drawer,
  Ico,
  InfoGrid,
  Modal,
  Table,
  ToastProvider,
  useToast,
  type Column,
} from "@heitsi/ui";
import {
  registerDevice,
  bindDevice,
  unbindDevice,
  deactivateDevice,
  type ActionResult,
} from "@/lib/actions/devices";

export interface Device {
  id: string;
  tenant_id: string;
  vehicle_id: string | null;
  serial: string;
  status: string;
  created_at: string;
}

export interface VehicleOption {
  id: string;
  plate: string | null;
}

const STATUS_VARIANT: Record<string, "ok" | "warn" | "crit"> = {
  active: "ok",
  inactive: "crit",
};

function statusBadge(status: string) {
  const variant = STATUS_VARIANT[status] ?? "warn";
  return <Badge variant={variant}>{status}</Badge>;
}

function bindBadge(vehicleId: string | null) {
  return vehicleId ? (
    <Badge variant="teal">Bound</Badge>
  ) : (
    <Badge variant="outline">Unbound</Badge>
  );
}

function DevicesScreen({
  initialDevices,
  vehicles,
}: {
  initialDevices: Device[];
  vehicles: VehicleOption[];
}) {
  const { toast } = useToast();
  const [pending, startTransition] = useTransition();

  const [query, setQuery] = useState("");
  const [registerOpen, setRegisterOpen] = useState(false);
  const [selected, setSelected] = useState<Device | null>(null);
  const [confirmUnbind, setConfirmUnbind] = useState<Device | null>(null);
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState<string | null>(null);

  const devices = initialDevices;

  const vehicleLabel = useMemo(() => {
    const m = new Map<string, string>();
    for (const v of vehicles) m.set(v.id, v.plate ?? v.id);
    return m;
  }, [vehicles]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return devices;
    return devices.filter((d) => d.serial.toLowerCase().includes(q));
  }, [devices, query]);

  function resetFormState() {
    setFieldErrors({});
    setFormError(null);
  }

  /** Run a void-result Server Action (bind/unbind/deactivate). */
  function runAction(
    action: (fd: FormData) => Promise<ActionResult>,
    fd: FormData,
    onSuccess: () => void,
    successMsg: string,
  ) {
    resetFormState();
    startTransition(async () => {
      const res = await action(fd);
      if (res.ok) {
        toast(successMsg, { variant: "ok" });
        onSuccess();
      } else {
        setFormError(res.error || "Couldn't save — check the highlighted fields.");
        setFieldErrors(res.fields ?? {});
      }
    });
  }

  /** Register returns {ok,id}; we toast + close on success. */
  function runRegister(fd: FormData) {
    resetFormState();
    startTransition(async () => {
      const res = await registerDevice(fd);
      if (res.ok) {
        toast("Device registered", { variant: "ok" });
        setRegisterOpen(false);
      } else {
        setFormError(res.error || "Couldn't register — check the serial.");
        setFieldErrors(res.fields ?? {});
      }
    });
  }

  const columns: Column<Device>[] = [
    { key: "serial", header: "Serial", render: (d) => d.serial, mono: true, strong: true },
    { key: "bind", header: "Bind", render: (d) => bindBadge(d.vehicle_id) },
    { key: "status", header: "Status", render: (d) => statusBadge(d.status) },
    {
      key: "created",
      header: "Registered",
      render: (d) => new Date(d.created_at).toLocaleDateString(),
      mono: true,
    },
  ];

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16, position: "relative" }}>
      <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 12 }}>
        <input
          className="search"
          type="search"
          placeholder="Filter by serial…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          aria-label="Filter devices"
        />
        <Btn
          variant="pri"
          onClick={() => {
            resetFormState();
            setRegisterOpen(true);
          }}
        >
          <Ico name="plus" size={16} /> Register device
        </Btn>
      </div>

      {devices.length === 0 ? (
        <div className="card" style={{ textAlign: "center", padding: 48 }}>
          <h2 className="h2">No devices registered</h2>
          <p className="t3" style={{ maxWidth: 380, margin: "8px auto 16px" }}>
            Register an MC105 by its serial, then bind it to a vehicle.
          </p>
          <Btn variant="pri" onClick={() => setRegisterOpen(true)}>
            <Ico name="plus" size={16} /> Register device
          </Btn>
        </div>
      ) : filtered.length === 0 ? (
        <div className="card" style={{ textAlign: "center", padding: 48 }}>
          <h2 className="h2">No results</h2>
          <p className="t3" style={{ margin: "8px 0 16px" }}>
            No devices match your filters. Clear filters to see all.
          </p>
          <Btn onClick={() => setQuery("")}>Clear filters</Btn>
        </div>
      ) : (
        <div className="card" style={{ padding: 0 }}>
          <Table<Device>
            columns={columns}
            rows={filtered}
            rowKey={(d) => d.id}
            selectedKey={selected?.id ?? null}
            onRowClick={(d) => {
              resetFormState();
              setSelected(d);
            }}
          />
        </div>
      )}

      {/* Register modal */}
      <Modal
        open={registerOpen}
        onClose={() => setRegisterOpen(false)}
        title="Register device"
        icon={<Ico name="cpu" size={18} />}
        footer={
          <>
            <Btn onClick={() => setRegisterOpen(false)}>Cancel</Btn>
            <Btn variant="pri" type="submit" form="register-device-form" disabled={pending}>
              {pending ? "Registering…" : "Register device"}
            </Btn>
          </>
        }
      >
        <form
          id="register-device-form"
          onSubmit={(e) => {
            e.preventDefault();
            const fd = new FormData(e.currentTarget);
            runRegister(fd);
          }}
        >
          {formError ? <p className="fhint" style={{ color: "var(--crit)" }}>{formError}</p> : null}
          <div className="field">
            <label className="flabel">
              Serial <span className="req">*</span>
            </label>
            <input className="tin mono" name="serial" required autoFocus placeholder="MC105 serial" />
            {fieldErrors.serial ? (
              <p className="fhint" style={{ color: "var(--crit)" }}>{fieldErrors.serial}</p>
            ) : null}
            <p className="fhint">Registration is idempotent on the globally-unique serial.</p>
          </div>
        </form>
      </Modal>

      {/* Bind / unbind drawer */}
      <Drawer
        open={selected != null}
        onClose={() => setSelected(null)}
        header={
          selected ? (
            <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
              <h2 className="h2 mono" style={{ margin: 0 }}>{selected.serial}</h2>
              {bindBadge(selected.vehicle_id)}
            </div>
          ) : null
        }
        footer={
          selected ? (
            <div style={{ display: "flex", justifyContent: "space-between", gap: 8 }}>
              {selected.vehicle_id ? (
                <Btn variant="danger" onClick={() => setConfirmUnbind(selected)}>
                  Unbind device
                </Btn>
              ) : (
                <span />
              )}
              <div style={{ display: "flex", gap: 8 }}>
                <Btn onClick={() => setSelected(null)}>Close</Btn>
                {!selected.vehicle_id ? (
                  <Btn variant="pri" type="submit" form="bind-device-form" disabled={pending}>
                    {pending ? "Binding…" : "Bind device"}
                  </Btn>
                ) : null}
              </div>
            </div>
          ) : null
        }
      >
        {selected ? (
          <>
            {!selected.vehicle_id ? (
              <form
                id="bind-device-form"
                onSubmit={(e) => {
                  e.preventDefault();
                  const fd = new FormData(e.currentTarget);
                  fd.set("id", selected.id);
                  runAction(bindDevice, fd, () => setSelected(null), "Device bound");
                }}
              >
                {formError ? <p className="fhint" style={{ color: "var(--crit)" }}>{formError}</p> : null}
                <div className="field">
                  <label className="flabel">
                    Bind to vehicle <span className="req">*</span>
                  </label>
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
                  {fieldErrors.vehicle_id ? (
                    <p className="fhint" style={{ color: "var(--crit)" }}>{fieldErrors.vehicle_id}</p>
                  ) : null}
                </div>
              </form>
            ) : (
              <p className="t3" style={{ margin: "0 0 16px" }}>
                Bound to <strong>{vehicleLabel.get(selected.vehicle_id) ?? selected.vehicle_id}</strong>. Unbind it to
                rebind to a different vehicle.
              </p>
            )}
            <div style={{ marginTop: 16 }}>
              <InfoGrid
                rows={[
                  { key: "Device ID", value: <span className="mono">{selected.id}</span> },
                  { key: "Serial", value: <span className="mono">{selected.serial}</span> },
                  { key: "Status", value: statusBadge(selected.status) },
                  {
                    key: "Vehicle",
                    value: selected.vehicle_id ? (
                      <span className="mono">{selected.vehicle_id}</span>
                    ) : (
                      <Badge variant="outline">Unbound</Badge>
                    ),
                  },
                  { key: "Registered", value: new Date(selected.created_at).toLocaleString() },
                ]}
              />
            </div>
            {selected.status === "active" ? (
              <div style={{ marginTop: 16, borderTop: "1px solid var(--line)", paddingTop: 16 }}>
                <Btn
                  variant="danger"
                  disabled={pending}
                  onClick={() => {
                    const fd = new FormData();
                    fd.set("id", selected.id);
                    runAction(deactivateDevice, fd, () => setSelected(null), "Device deactivated");
                  }}
                >
                  Deactivate device
                </Btn>
              </div>
            ) : null}
          </>
        ) : null}
      </Drawer>

      {/* Unbind destructive confirm */}
      <Modal
        open={confirmUnbind != null}
        onClose={() => setConfirmUnbind(null)}
        destructive
        title="Unbind device"
        icon={<Ico name="alert" size={18} />}
        footer={
          <>
            <Btn autoFocus onClick={() => setConfirmUnbind(null)}>
              Cancel
            </Btn>
            <Btn
              variant="danger"
              disabled={pending}
              onClick={() => {
                const target = confirmUnbind;
                if (!target) return;
                const fd = new FormData();
                fd.set("id", target.id);
                runAction(
                  unbindDevice,
                  fd,
                  () => {
                    setConfirmUnbind(null);
                    setSelected(null);
                  },
                  "Device unbound",
                );
              }}
            >
              {pending ? "Unbinding…" : "Unbind device"}
            </Btn>
          </>
        }
      >
        <p style={{ margin: 0 }}>
          {confirmUnbind
            ? `Unbind this device from ${vehicleLabel.get(confirmUnbind.vehicle_id ?? "") ?? "its vehicle"}? It will stop appearing in tracking until rebound.`
            : null}
        </p>
      </Modal>
    </div>
  );
}

/** DevicesClient — wraps the screen in the ToastProvider; RSC passes devices + vehicles. */
export function DevicesClient({
  initialDevices,
  vehicles,
}: {
  initialDevices: Device[];
  vehicles: VehicleOption[];
}) {
  return (
    <ToastProvider>
      <DevicesScreen initialDevices={initialDevices} vehicles={vehicles} />
    </ToastProvider>
  );
}
