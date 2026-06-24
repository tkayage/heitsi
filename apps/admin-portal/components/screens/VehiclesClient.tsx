"use client";

// components/screens/VehiclesClient.tsx — Vehicles screen client shell (ADMIN-03 / MGMT-03).
//
// Composes the shared @heitsi/ui kit (Table, Btn, Modal, Drawer, Badge, Toast). Server-fed rows +
// client filter; "New vehicle" opens a create Modal, a row click opens the detail/edit Drawer.
// Every mutation calls a Server Action (createVehicle / updateVehicle) — no direct read-model
// writes (T-08-20). Field-level errors come from the BFF {error,code,fields} envelope.
//
// BIND-STATUS NOTE (deviation, see SUMMARY): the UI-SPEC asks for a "device-bind status .badge",
// but the Plan-08-01 GET /admin/vehicles read model returns {id, tenant_id, fleet_id, plate,
// created_at} — it carries NO device linkage. Rather than fabricate a join the read endpoint does
// not provide, the status .badge reflects the FLEET-ASSIGNMENT the row DOES carry (Assigned to a
// fleet / Unassigned). True device-bind status would need the device read joined per-vehicle; the
// Devices screen + Onboarding own the bind itself. Gap noted for a follow-up.
//
// NOTE (deviation): no delete-vehicle route exists in the Phase-7 write API (only create + PATCH).
// The destructive delete affordance is omitted (08-04 removeUser precedent) — no dead button.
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
import { createVehicle, updateVehicle, type ActionResult } from "@/lib/actions/vehicles";

export interface Vehicle {
  id: string;
  tenant_id: string;
  fleet_id: string | null;
  plate: string | null;
  created_at: string;
}

function fleetBadge(fleetId: string | null) {
  return fleetId ? (
    <Badge variant="teal">In fleet</Badge>
  ) : (
    <Badge variant="outline">Unassigned</Badge>
  );
}

function VehiclesScreen({ initialVehicles }: { initialVehicles: Vehicle[] }) {
  const { toast } = useToast();
  const [pending, startTransition] = useTransition();

  const [query, setQuery] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [selected, setSelected] = useState<Vehicle | null>(null);
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState<string | null>(null);

  const vehicles = initialVehicles;

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return vehicles;
    return vehicles.filter(
      (v) => (v.plate ?? "").toLowerCase().includes(q) || v.id.toLowerCase().includes(q),
    );
  }, [vehicles, query]);

  function resetFormState() {
    setFieldErrors({});
    setFormError(null);
  }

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

  const columns: Column<Vehicle>[] = [
    {
      key: "plate",
      header: "Plate",
      render: (v) => v.plate ?? <span className="t3">— no plate —</span>,
      strong: true,
    },
    { key: "status", header: "Fleet", render: (v) => fleetBadge(v.fleet_id) },
    {
      key: "created",
      header: "Created",
      render: (v) => new Date(v.created_at).toLocaleDateString(),
      mono: true,
    },
  ];

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16, position: "relative" }}>
      <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 12 }}>
        <input
          className="search"
          type="search"
          placeholder="Filter vehicles…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          aria-label="Filter vehicles"
        />
        <Btn
          variant="pri"
          onClick={() => {
            resetFormState();
            setCreateOpen(true);
          }}
        >
          <Ico name="plus" size={16} /> New vehicle
        </Btn>
      </div>

      {vehicles.length === 0 ? (
        <div className="card" style={{ textAlign: "center", padding: 48 }}>
          <h2 className="h2">No vehicles yet</h2>
          <p className="t3" style={{ maxWidth: 380, margin: "8px auto 16px" }}>
            Add a vehicle, then bind an MC105 device to start receiving telemetry.
          </p>
          <Btn variant="pri" onClick={() => setCreateOpen(true)}>
            <Ico name="plus" size={16} /> New vehicle
          </Btn>
        </div>
      ) : filtered.length === 0 ? (
        <div className="card" style={{ textAlign: "center", padding: 48 }}>
          <h2 className="h2">No results</h2>
          <p className="t3" style={{ margin: "8px 0 16px" }}>
            No vehicles match your filters. Clear filters to see all.
          </p>
          <Btn onClick={() => setQuery("")}>Clear filters</Btn>
        </div>
      ) : (
        <div className="card" style={{ padding: 0 }}>
          <Table<Vehicle>
            columns={columns}
            rows={filtered}
            rowKey={(v) => v.id}
            selectedKey={selected?.id ?? null}
            onRowClick={(v) => {
              resetFormState();
              setSelected(v);
            }}
          />
        </div>
      )}

      {/* Create modal */}
      <Modal
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        title="New vehicle"
        icon={<Ico name="truck" size={18} />}
        footer={
          <>
            <Btn onClick={() => setCreateOpen(false)}>Cancel</Btn>
            <Btn variant="pri" type="submit" form="create-vehicle-form" disabled={pending}>
              {pending ? "Creating…" : "Create vehicle"}
            </Btn>
          </>
        }
      >
        <form
          id="create-vehicle-form"
          onSubmit={(e) => {
            e.preventDefault();
            const fd = new FormData(e.currentTarget);
            runAction(createVehicle, fd, () => setCreateOpen(false), "Vehicle created");
          }}
        >
          {formError ? <p className="fhint" style={{ color: "var(--crit)" }}>{formError}</p> : null}
          <div className="field">
            <label className="flabel">Plate</label>
            <input className="tin" name="plate" autoFocus placeholder="optional" />
            {fieldErrors.plate ? (
              <p className="fhint" style={{ color: "var(--crit)" }}>{fieldErrors.plate}</p>
            ) : null}
          </div>
          <div className="field">
            <label className="flabel">Fleet ID</label>
            <input className="tin mono" name="fleet_id" placeholder="optional — fleet uuid" />
            {fieldErrors.fleet_id ? (
              <p className="fhint" style={{ color: "var(--crit)" }}>{fieldErrors.fleet_id}</p>
            ) : null}
          </div>
        </form>
      </Modal>

      {/* Detail / edit drawer */}
      <Drawer
        open={selected != null}
        onClose={() => setSelected(null)}
        header={
          selected ? (
            <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
              <h2 className="h2" style={{ margin: 0 }}>
                {selected.plate ?? "Vehicle"}
              </h2>
              {fleetBadge(selected.fleet_id)}
            </div>
          ) : null
        }
        footer={
          selected ? (
            <div style={{ display: "flex", justifyContent: "flex-end", gap: 8 }}>
              <Btn onClick={() => setSelected(null)}>Close</Btn>
              <Btn variant="pri" type="submit" form="edit-vehicle-form" disabled={pending}>
                {pending ? "Saving…" : "Save changes"}
              </Btn>
            </div>
          ) : null
        }
      >
        {selected ? (
          <form
            id="edit-vehicle-form"
            onSubmit={(e) => {
              e.preventDefault();
              const fd = new FormData(e.currentTarget);
              fd.set("id", selected.id);
              runAction(updateVehicle, fd, () => setSelected(null), "Changes saved");
            }}
          >
            {formError ? <p className="fhint" style={{ color: "var(--crit)" }}>{formError}</p> : null}
            <div className="field">
              <label className="flabel">Plate</label>
              <input className="tin" name="plate" defaultValue={selected.plate ?? ""} />
              {fieldErrors.plate ? (
                <p className="fhint" style={{ color: "var(--crit)" }}>{fieldErrors.plate}</p>
              ) : null}
            </div>
            <div className="field">
              <label className="flabel">Fleet ID</label>
              <input className="tin mono" name="fleet_id" defaultValue={selected.fleet_id ?? ""} placeholder="optional — fleet uuid" />
              {fieldErrors.fleet_id ? (
                <p className="fhint" style={{ color: "var(--crit)" }}>{fieldErrors.fleet_id}</p>
              ) : null}
            </div>
            <div style={{ marginTop: 16 }}>
              <InfoGrid
                rows={[
                  { key: "Vehicle ID", value: <span className="mono">{selected.id}</span> },
                  {
                    key: "Fleet",
                    value: selected.fleet_id ? (
                      <span className="mono">{selected.fleet_id}</span>
                    ) : (
                      <Badge variant="outline">Unassigned</Badge>
                    ),
                  },
                  { key: "Created", value: new Date(selected.created_at).toLocaleString() },
                ]}
              />
            </div>
          </form>
        ) : null}
      </Drawer>
    </div>
  );
}

/** VehiclesClient — wraps the screen in the ToastProvider; RSC passes server-fetched rows. */
export function VehiclesClient({ initialVehicles }: { initialVehicles: Vehicle[] }) {
  return (
    <ToastProvider>
      <VehiclesScreen initialVehicles={initialVehicles} />
    </ToastProvider>
  );
}
