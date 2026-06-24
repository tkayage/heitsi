"use client";

// components/screens/CustomersClient.tsx — Customers screen client shell (ADMIN-02 / MGMT-01).
//
// Composes the shared @heitsi/ui kit (Table, Btn, Modal, Drawer, Badge, Toast) — no one-off
// components. Server-fed rows (from the RSC page) + client-side filter; the "New customer" CTA
// opens a create Modal, a row click opens the detail Drawer (edit), and the deactivate flow is a
// destructive confirm Modal. Every mutation calls a Server Action (createCustomer / updateCustomer
// / deactivateCustomer) — the UI issues NO direct read-model writes (T-08-16). Field-level errors
// come from the BFF {error,code,fields} envelope the action returns.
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
  createCustomer,
  updateCustomer,
  deactivateCustomer,
  type ActionResult,
} from "@/lib/actions/customers";

export interface Customer {
  id: string;
  tenant_id: string;
  name: string;
  status: string;
  created_at: string;
}

const STATUS_VARIANT: Record<string, "ok" | "warn" | "crit"> = {
  active: "ok",
  inactive: "crit",
};

function statusBadge(status: string) {
  const variant = STATUS_VARIANT[status] ?? "warn";
  return <Badge variant={variant}>{status}</Badge>;
}

/**
 * Render a created-at timestamp defensively (WR-04). `created_at` is assumed to be an
 * ISO-8601 string from the BFF, but a non-standard format / epoch number / null would
 * otherwise surface the literal "Invalid Date" to the operator. Guard the parse and
 * fall back to an em-dash. `mode` picks date-only (table) vs date+time (detail drawer).
 */
function formatCreatedAt(value: string, mode: "date" | "datetime" = "date"): string {
  const d = new Date(value);
  if (isNaN(d.getTime())) return "—";
  return mode === "datetime" ? d.toLocaleString() : d.toLocaleDateString();
}

/** Inner component (needs the ToastProvider context, so it is wrapped below). */
function CustomersScreen({ initialCustomers }: { initialCustomers: Customer[] }) {
  const { toast } = useToast();
  const [pending, startTransition] = useTransition();

  const [query, setQuery] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [confirmDeactivate, setConfirmDeactivate] = useState<Customer | null>(null);
  const [selected, setSelected] = useState<Customer | null>(null);
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState<string | null>(null);

  const customers = initialCustomers;

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return customers;
    return customers.filter((c) => c.name.toLowerCase().includes(q));
  }, [customers, query]);

  function resetFormState() {
    setFieldErrors({});
    setFormError(null);
  }

  /** Run a Server Action; on success fire a toast + close, on error surface field-level errors. */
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
        // Revalidation (revalidatePath in the action) refreshes the server rows on the next paint.
      } else {
        setFormError(res.error || "Couldn't save — check the highlighted fields.");
        setFieldErrors(res.fields ?? {});
      }
    });
  }

  const columns: Column<Customer>[] = [
    { key: "name", header: "Name", render: (c) => c.name, strong: true },
    { key: "status", header: "Status", render: (c) => statusBadge(c.status) },
    {
      key: "created",
      header: "Created",
      render: (c) => formatCreatedAt(c.created_at, "date"),
      mono: true,
    },
  ];

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16, position: "relative" }}>
      {/* Toolbar: filter + primary CTA */}
      <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 12 }}>
        <input
          className="search"
          type="search"
          placeholder="Filter customers…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          aria-label="Filter customers"
        />
        <Btn
          variant="pri"
          onClick={() => {
            resetFormState();
            setCreateOpen(true);
          }}
        >
          <Ico name="plus" size={16} /> New customer
        </Btn>
      </div>

      {/* List / empty states */}
      {customers.length === 0 ? (
        <div className="card" style={{ textAlign: "center", padding: 48 }}>
          <h2 className="h2">No customers yet</h2>
          <p className="t3" style={{ maxWidth: 380, margin: "8px auto 16px" }}>
            Create your first customer to start managing their fleets and devices.
          </p>
          <Btn variant="pri" onClick={() => setCreateOpen(true)}>
            <Ico name="plus" size={16} /> New customer
          </Btn>
        </div>
      ) : filtered.length === 0 ? (
        <div className="card" style={{ textAlign: "center", padding: 48 }}>
          <h2 className="h2">No results</h2>
          <p className="t3" style={{ margin: "8px 0 16px" }}>
            No customers match your filters. Clear filters to see all.
          </p>
          <Btn onClick={() => setQuery("")}>Clear filters</Btn>
        </div>
      ) : (
        <div className="card" style={{ padding: 0 }}>
          <Table<Customer>
            columns={columns}
            rows={filtered}
            rowKey={(c) => c.id}
            selectedKey={selected?.id ?? null}
            onRowClick={(c) => {
              resetFormState();
              setSelected(c);
            }}
          />
        </div>
      )}

      {/* Create modal */}
      <Modal
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        title="New customer"
        icon={<Ico name="users" size={18} />}
        footer={
          <>
            <Btn onClick={() => setCreateOpen(false)}>Cancel</Btn>
            <Btn variant="pri" type="submit" form="create-customer-form" disabled={pending}>
              {pending ? "Creating…" : "Create customer"}
            </Btn>
          </>
        }
      >
        <form
          id="create-customer-form"
          onSubmit={(e) => {
            e.preventDefault();
            const fd = new FormData(e.currentTarget);
            runAction(createCustomer, fd, () => setCreateOpen(false), "Customer created");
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
        </form>
      </Modal>

      {/* Detail / edit drawer */}
      <Drawer
        open={selected != null}
        onClose={() => setSelected(null)}
        header={
          selected ? (
            <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
              <h2 className="h2" style={{ margin: 0 }}>{selected.name}</h2>
              {statusBadge(selected.status)}
            </div>
          ) : null
        }
        footer={
          selected ? (
            <div style={{ display: "flex", justifyContent: "space-between", gap: 8 }}>
              <Btn
                variant="danger"
                onClick={() => {
                  setConfirmDeactivate(selected);
                }}
                disabled={selected.status === "inactive"}
              >
                Deactivate
              </Btn>
              <div style={{ display: "flex", gap: 8 }}>
                <Btn onClick={() => setSelected(null)}>Close</Btn>
                <Btn variant="pri" type="submit" form="edit-customer-form" disabled={pending}>
                  {pending ? "Saving…" : "Save changes"}
                </Btn>
              </div>
            </div>
          ) : null
        }
      >
        {selected ? (
          <form
            id="edit-customer-form"
            onSubmit={(e) => {
              e.preventDefault();
              const fd = new FormData(e.currentTarget);
              fd.set("id", selected.id);
              runAction(updateCustomer, fd, () => setSelected(null), "Changes saved");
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
                  { key: "Customer ID", value: <span className="mono">{selected.id}</span> },
                  { key: "Status", value: statusBadge(selected.status) },
                  {
                    key: "Created",
                    value: formatCreatedAt(selected.created_at, "datetime"),
                  },
                ]}
              />
            </div>
          </form>
        ) : null}
      </Drawer>

      {/* Deactivate destructive confirm */}
      <Modal
        open={confirmDeactivate != null}
        onClose={() => setConfirmDeactivate(null)}
        destructive
        title="Deactivate customer"
        icon={<Ico name="alert" size={18} />}
        footer={
          <>
            {/* Default-focus the safe escape (Cancel) per the UI-SPEC destructive contract. */}
            <Btn autoFocus onClick={() => setConfirmDeactivate(null)}>
              Cancel
            </Btn>
            <Btn
              variant="danger"
              disabled={pending}
              onClick={() => {
                const target = confirmDeactivate;
                if (!target) return;
                const fd = new FormData();
                fd.set("id", target.id);
                runAction(
                  deactivateCustomer,
                  fd,
                  () => {
                    setConfirmDeactivate(null);
                    setSelected(null);
                  },
                  "Customer deactivated",
                );
              }}
            >
              {pending ? "Deactivating…" : "Deactivate"}
            </Btn>
          </>
        }
      >
        <p style={{ margin: 0 }}>
          Deactivate this customer? Their users lose access until reactivated.
        </p>
      </Modal>
    </div>
  );
}

/**
 * CustomersClient — wraps the screen in the ToastProvider so success/error feedback can fire.
 * The RSC page passes the server-fetched rows in via `initialCustomers`.
 */
export function CustomersClient({ initialCustomers }: { initialCustomers: Customer[] }) {
  return (
    <ToastProvider>
      <CustomersScreen initialCustomers={initialCustomers} />
    </ToastProvider>
  );
}
