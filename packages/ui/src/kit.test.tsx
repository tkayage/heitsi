import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { AdminShell, Badge, Btn, Table, type Column, type NavItem } from "./index";

afterEach(cleanup);

// These tests prove the kit primitives are PROP-DRIVEN and render the canonical .hs classes
// from hifi-styles.css — the structural guarantee that they are reusable across the admin
// and (future) customer portals (user directive #2). No CSS is loaded; we assert on classes.

describe("Btn", () => {
  it("renders the .btn class and the requested variant class", () => {
    render(<Btn variant="pri">Save</Btn>);
    const btn = screen.getByRole("button", { name: "Save" });
    expect(btn).toHaveClass("btn");
    expect(btn).toHaveClass("pri");
  });

  it("renders only .btn for the default variant (no stray variant class)", () => {
    render(<Btn>Plain</Btn>);
    const btn = screen.getByRole("button", { name: "Plain" });
    expect(btn.className.trim()).toBe("btn");
  });
});

describe("Badge", () => {
  it("renders the .badge class and the status variant", () => {
    render(<Badge variant="ok">Online</Badge>);
    const badge = screen.getByText("Online");
    expect(badge).toHaveClass("badge");
    expect(badge).toHaveClass("ok");
  });
});

interface Row {
  id: string;
  name: string;
  status: string;
}

describe("Table", () => {
  const columns: Column<Row>[] = [
    { key: "name", header: "Name", render: (r) => r.name, strong: true },
    { key: "status", header: "Status", render: (r) => r.status },
  ];
  const rows: Row[] = [
    { id: "a", name: "Acme Fleet", status: "active" },
    { id: "b", name: "Globex", status: "pending" },
  ];

  it("renders the .table class with the rows passed as props", () => {
    const { container } = render(
      <Table<Row> columns={columns} rows={rows} rowKey={(r) => r.id} />,
    );
    const table = container.querySelector("table");
    expect(table).not.toBeNull();
    expect(table).toHaveClass("table");
    // Each passed row renders its cells.
    expect(screen.getByText("Acme Fleet")).toBeInTheDocument();
    expect(screen.getByText("Globex")).toBeInTheDocument();
    expect(screen.getByText("active")).toBeInTheDocument();
    // The body has exactly the number of rows we passed.
    expect(container.querySelectorAll("tbody tr")).toHaveLength(rows.length);
  });

  it("marks the selected row with tr.sel", () => {
    const { container } = render(
      <Table<Row>
        columns={columns}
        rows={rows}
        rowKey={(r) => r.id}
        selectedKey="b"
      />,
    );
    const selected = container.querySelectorAll("tbody tr.sel");
    expect(selected).toHaveLength(1);
    expect(selected[0].textContent).toContain("Globex");
  });
});

describe("AdminShell", () => {
  const navItems: NavItem[] = [
    { key: "/", href: "/", label: "Dashboard", active: true },
    { key: "/customers", href: "/customers", label: "Customers" },
  ];

  it("renders the .hs.app frame with the nav items passed as props", () => {
    const { container } = render(
      <AdminShell navItems={navItems} title="Reports">
        <p>content</p>
      </AdminShell>,
    );
    const app = container.querySelector(".hs.app");
    expect(app).not.toBeNull();
    // Nav items render (scoped to the sidebar nav) with the passed labels.
    const nav = container.querySelector(".nav");
    expect(nav).not.toBeNull();
    const navLabels = Array.from(nav!.querySelectorAll(".navitem")).map(
      (el) => el.textContent,
    );
    expect(navLabels).toHaveLength(navItems.length);
    expect(navLabels.some((t) => t?.includes("Dashboard"))).toBe(true);
    expect(navLabels.some((t) => t?.includes("Customers"))).toBe(true);
    // The active item carries the reserved accent class .navitem.on.
    const active = container.querySelector(".navitem.on");
    expect(active?.textContent).toContain("Dashboard");
    // The topbar title renders separately from the nav.
    expect(container.querySelector(".topbar .h1")?.textContent).toBe("Reports");
    // Children render inside .content.
    expect(container.querySelector(".content")?.textContent).toContain("content");
  });
});
