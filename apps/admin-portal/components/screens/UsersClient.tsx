"use client";

// components/screens/UsersClient.tsx — Users & Roles screen client shell (ADMIN-05 / MGMT-06).
//
// Composes the shared @heitsi/ui kit (Table, Btn, Modal, Badge, Toast) — no one-off components.
// Server-fed rows (from the RSC page) + client-side filter; the "Invite user" CTA opens an invite
// Modal (email + role select.tin → inviteUser), and each row carries an inline role-change select
// (→ updateUserRole). Every mutation is a Server Action — the UI issues NO direct read-model writes
// (T-08-16); field-level errors come from the BFF {error,code,fields} envelope.
//
// REMOVE-USER: the Phase-7 write API exposes NO remove/delete-user route (only POST /admin/users +
// PATCH /admin/users/{id} exist — see services/device-gateway/api/routes.go mountAdminWriteRoutes).
// Per the plan's "verify against routes.go … do NOT guess", the destructive remove control is NOT
// wired here (fabricating a non-existent endpoint would break the write contract). It returns when
// the backend ships the route. Documented in the plan SUMMARY as a deviation.
import { useMemo, useState, useTransition } from "react";
import {
  Badge,
  Btn,
  Ico,
  Modal,
  Table,
  ToastProvider,
  useToast,
  type BadgeVariant,
  type Column,
} from "@heitsi/ui";
import {
  inviteUser,
  updateUserRole,
  type ActionResult,
  type UserRole,
} from "@/lib/actions/users";

export interface User {
  id: string;
  tenant_id: string;
  email: string;
  role: string;
  created_at: string;
  idp_sub?: string | null;
}

const ROLES: UserRole[] = ["operator", "tenant-admin", "viewer"];

const ROLE_VARIANT: Record<string, BadgeVariant> = {
  operator: "accent",
  "tenant-admin": "teal",
  viewer: "outline",
};

function roleBadge(role: string) {
  return <Badge variant={ROLE_VARIANT[role] ?? "default"}>{role}</Badge>;
}

function UsersScreen({ initialUsers }: { initialUsers: User[] }) {
  const { toast } = useToast();
  const [pending, startTransition] = useTransition();

  const [query, setQuery] = useState("");
  const [inviteOpen, setInviteOpen] = useState(false);
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState<string | null>(null);

  const users = initialUsers;

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return users;
    return users.filter(
      (u) => u.email.toLowerCase().includes(q) || u.role.toLowerCase().includes(q),
    );
  }, [users, query]);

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

  /** Inline per-row role change → updateUserRole (no modal; immediate Server Action). */
  function onRoleChange(user: User, role: string) {
    if (role === user.role) return;
    const fd = new FormData();
    fd.set("id", user.id);
    fd.set("role", role);
    runAction(updateUserRole, fd, () => undefined, "Changes saved");
  }

  const columns: Column<User>[] = [
    { key: "email", header: "Email", render: (u) => u.email, strong: true },
    { key: "role", header: "Role", render: (u) => roleBadge(u.role) },
    {
      key: "change-role",
      header: "Change role",
      render: (u) => (
        <select
          className="tin"
          defaultValue={u.role}
          aria-label={`Change role for ${u.email}`}
          disabled={pending}
          onClick={(e) => e.stopPropagation()}
          onChange={(e) => onRoleChange(u, e.target.value)}
        >
          {ROLES.map((r) => (
            <option key={r} value={r}>
              {r}
            </option>
          ))}
        </select>
      ),
    },
    {
      key: "created",
      header: "Created",
      render: (u) => new Date(u.created_at).toLocaleDateString(),
      mono: true,
    },
  ];

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16, position: "relative" }}>
      <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 12 }}>
        <input
          className="search"
          type="search"
          placeholder="Filter users…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          aria-label="Filter users"
        />
        <Btn
          variant="pri"
          onClick={() => {
            resetFormState();
            setInviteOpen(true);
          }}
        >
          <Ico name="plus" size={16} /> Invite user
        </Btn>
      </div>

      {users.length === 0 ? (
        <div className="card" style={{ textAlign: "center", padding: 48 }}>
          <h2 className="h2">No users yet</h2>
          <p className="t3" style={{ maxWidth: 400, margin: "8px auto 16px" }}>
            Invite operators, tenant-admins, or viewers to access this tenant.
          </p>
          <Btn variant="pri" onClick={() => setInviteOpen(true)}>
            <Ico name="plus" size={16} /> Invite user
          </Btn>
        </div>
      ) : filtered.length === 0 ? (
        <div className="card" style={{ textAlign: "center", padding: 48 }}>
          <h2 className="h2">No results</h2>
          <p className="t3" style={{ margin: "8px 0 16px" }}>
            No users match your filters. Clear filters to see all.
          </p>
          <Btn onClick={() => setQuery("")}>Clear filters</Btn>
        </div>
      ) : (
        <div className="card" style={{ padding: 0 }}>
          <Table<User> columns={columns} rows={filtered} rowKey={(u) => u.id} />
        </div>
      )}

      {/* Invite modal */}
      <Modal
        open={inviteOpen}
        onClose={() => setInviteOpen(false)}
        title="Invite user"
        icon={<Ico name="shield" size={18} />}
        footer={
          <>
            <Btn onClick={() => setInviteOpen(false)}>Cancel</Btn>
            <Btn variant="pri" type="submit" form="invite-user-form" disabled={pending}>
              {pending ? "Inviting…" : "Invite user"}
            </Btn>
          </>
        }
      >
        <form
          id="invite-user-form"
          onSubmit={(e) => {
            e.preventDefault();
            const fd = new FormData(e.currentTarget);
            runAction(inviteUser, fd, () => setInviteOpen(false), "User created");
          }}
        >
          {formError ? <p className="fhint" style={{ color: "var(--crit)" }}>{formError}</p> : null}
          <div className="field">
            <label className="flabel">
              Email <span className="req">*</span>
            </label>
            <input className="tin" name="email" type="email" required autoFocus />
            {fieldErrors.email ? (
              <p className="fhint" style={{ color: "var(--crit)" }}>{fieldErrors.email}</p>
            ) : null}
          </div>
          <div className="field" style={{ marginTop: 12 }}>
            <label className="flabel">
              Role <span className="req">*</span>
            </label>
            <select className="tin" name="role" defaultValue="viewer" required>
              {ROLES.map((r) => (
                <option key={r} value={r}>
                  {r}
                </option>
              ))}
            </select>
            {fieldErrors.role ? (
              <p className="fhint" style={{ color: "var(--crit)" }}>{fieldErrors.role}</p>
            ) : null}
          </div>
        </form>
      </Modal>
    </div>
  );
}

/**
 * UsersClient — wraps the screen in the ToastProvider so success/error feedback can fire.
 * The RSC page passes the server-fetched rows in via `initialUsers`.
 */
export function UsersClient({ initialUsers }: { initialUsers: User[] }) {
  return (
    <ToastProvider>
      <UsersScreen initialUsers={initialUsers} />
    </ToastProvider>
  );
}
