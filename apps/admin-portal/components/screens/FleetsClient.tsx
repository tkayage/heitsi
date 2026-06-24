"use client";

// components/screens/FleetsClient.tsx — Fleets screen client shell (ADMIN-03 / MGMT-02).
//
// Composes the shared @heitsi/ui kit (Table, Btn, Modal, Drawer, Badge, Toast) — no one-off
// components. Server-fed rows (from the RSC page) + client-side filter; "New fleet" opens a create
// Modal, a row click opens the detail/edit Drawer. Every mutation calls a Server Action
// (createFleet / updateFleet) — the UI issues NO direct read-model writes (T-08-20). Field-level
// errors come from the BFF {error,code,fields} envelope the action returns.
//
// NOTE (deviation, see SUMMARY): the Phase-7 write API exposes NO delete/deactivate-fleet route
// (only POST create + PATCH update). The UI-SPEC lists a delete-fleet destructive confirm, but
// fabricating a non-existent endpoint would violate the write contract (08-04 removeUser precedent).
// The destructive delete affordance is omitted until the backend ships the route — no dead button.
import { useMemo, useState, useTransition } from "react";
import {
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
import { createFleet, updateFleet, type ActionResult } from "@/lib/actions/fleets";

export interface Fleet {
  id: string;
  tenant_id: string;
  customer_id: string;
  name: string;
  created_at: string;
}

function FleetsScreen({ initialFleets }: { initialFleets: Fleet[] }) {
  const { toast } = useToast();
  const [pending, startTransition] = useTransition();

  const [query, setQuery] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [selected, setSelected] = useState<Fleet | null>(null);
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState<string | null>(null);

  const fleets = initialFleets;

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return fleets;
    return fleets.filter((f) => f.name.toLowerCase().includes(q));
  }, [fleets, query]);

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

  const columns: Column<Fleet>[] = [
    { key: "name", header: "Name", render: (f) => f.name, strong: true },
    {
      key: "customer",
      header: "Customer ID",
      render: (f) => <span className="mono">{f.customer_id}</span>,
      mono: true,
    },
    {
      key: "created",
      header: "Created",
      render: (f) => new Date(f.created_at).toLocaleDateString(),
      mono: true,
    },
  ];

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16, position: "relative" }}>
      <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 12 }}>
        <input
          className="search"
          type="search"
          placeholder="Filter fleets…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          aria-label="Filter fleets"
        />
        <Btn
          variant="pri"
          onClick={() => {
            resetFormState();
            setCreateOpen(true);
          }}
        >
          <Ico name="plus" size={16} /> New fleet
        </Btn>
      </div>

      {fleets.length === 0 ? (
        <div className="card" style={{ textAlign: "center", padding: 48 }}>
          <h2 className="h2">No fleets yet</h2>
          <p className="t3" style={{ maxWidth: 380, margin: "8px auto 16px" }}>
            Group vehicles into fleets to organize tracking and alerts.
          </p>
          <Btn variant="pri" onClick={() => setCreateOpen(true)}>
            <Ico name="plus" size={16} /> New fleet
          </Btn>
        </div>
      ) : filtered.length === 0 ? (
        <div className="card" style={{ textAlign: "center", padding: 48 }}>
          <h2 className="h2">No results</h2>
          <p className="t3" style={{ margin: "8px 0 16px" }}>
            No fleets match your filters. Clear filters to see all.
          </p>
          <Btn onClick={() => setQuery("")}>Clear filters</Btn>
        </div>
      ) : (
        <div className="card" style={{ padding: 0 }}>
          <Table<Fleet>
            columns={columns}
            rows={filtered}
            rowKey={(f) => f.id}
            selectedKey={selected?.id ?? null}
            onRowClick={(f) => {
              resetFormState();
              setSelected(f);
            }}
          />
        </div>
      )}

      {/* Create modal */}
      <Modal
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        title="New fleet"
        icon={<Ico name="layers" size={18} />}
        footer={
          <>
            <Btn onClick={() => setCreateOpen(false)}>Cancel</Btn>
            <Btn variant="pri" type="submit" form="create-fleet-form" disabled={pending}>
              {pending ? "Creating…" : "Create fleet"}
            </Btn>
          </>
        }
      >
        <form
          id="create-fleet-form"
          onSubmit={(e) => {
            e.preventDefault();
            const fd = new FormData(e.currentTarget);
            runAction(createFleet, fd, () => setCreateOpen(false), "Fleet created");
          }}
        >
          {formError ? <p className="fhint" style={{ color: "var(--crit)" }}>{formError}</p> : null}
          <div className="field">
            <label className="flabel">
              Name <span className="req">*</span>
            </label>
            <input className="tin" name="name" required autoFocus />
            {fieldErrors.name ? (
              <p className="fhint" style={{ color: "var(--crit)" }}>{fieldErrors.name}</p>
            ) : null}
          </div>
          <div className="field">
            <label className="flabel">
              Customer ID <span className="req">*</span>
            </label>
            <input className="tin mono" name="customer_id" required placeholder="customer uuid" />
            {fieldErrors.customer_id ? (
              <p className="fhint" style={{ color: "var(--crit)" }}>{fieldErrors.customer_id}</p>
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
            <h2 className="h2" style={{ margin: 0 }}>{selected.name}</h2>
          ) : null
        }
        footer={
          selected ? (
            <div style={{ display: "flex", justifyContent: "flex-end", gap: 8 }}>
              <Btn onClick={() => setSelected(null)}>Close</Btn>
              <Btn variant="pri" type="submit" form="edit-fleet-form" disabled={pending}>
                {pending ? "Saving…" : "Save changes"}
              </Btn>
            </div>
          ) : null
        }
      >
        {selected ? (
          <form
            id="edit-fleet-form"
            onSubmit={(e) => {
              e.preventDefault();
              const fd = new FormData(e.currentTarget);
              fd.set("id", selected.id);
              runAction(updateFleet, fd, () => setSelected(null), "Changes saved");
            }}
          >
            {formError ? <p className="fhint" style={{ color: "var(--crit)" }}>{formError}</p> : null}
            <div className="field">
              <label className="flabel">
                Name <span className="req">*</span>
              </label>
              <input className="tin" name="name" defaultValue={selected.name} required />
              {fieldErrors.name ? (
                <p className="fhint" style={{ color: "var(--crit)" }}>{fieldErrors.name}</p>
              ) : null}
            </div>
            <div style={{ marginTop: 16 }}>
              <InfoGrid
                rows={[
                  { key: "Fleet ID", value: <span className="mono">{selected.id}</span> },
                  { key: "Customer ID", value: <span className="mono">{selected.customer_id}</span> },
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

/** FleetsClient — wraps the screen in the ToastProvider; RSC passes server-fetched rows. */
export function FleetsClient({ initialFleets }: { initialFleets: Fleet[] }) {
  return (
    <ToastProvider>
      <FleetsScreen initialFleets={initialFleets} />
    </ToastProvider>
  );
}
