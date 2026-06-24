"use client";

import {
  createContext,
  useCallback,
  useContext,
  useMemo,
  useState,
  type ReactNode,
} from "react";

/**
 * Toast — the canonical `#hs-toasts .hs-toast` action-feedback primitive from hifi-styles.css
 * (`.crit .warn .accent`, `.tic`). Prop-driven; the ToastProvider + useToast hook let any
 * screen fire feedback after a Server Action. No admin assumptions, portable across portals.
 */
export type ToastVariant = "default" | "ok" | "accent" | "warn" | "crit";

export interface ToastItem {
  id: number;
  message: ReactNode;
  variant: ToastVariant;
  icon?: ReactNode;
}

interface ToastContextValue {
  toast: (message: ReactNode, opts?: { variant?: ToastVariant; icon?: ReactNode }) => void;
}

const ToastContext = createContext<ToastContextValue | null>(null);

export function useToast(): ToastContextValue {
  const ctx = useContext(ToastContext);
  if (!ctx) {
    throw new Error("useToast must be used within a <ToastProvider>");
  }
  return ctx;
}

export interface ToastProviderProps {
  children: ReactNode;
  /** Auto-dismiss delay in ms (default 3500). */
  duration?: number;
}

export function ToastProvider({ children, duration = 3500 }: ToastProviderProps) {
  const [items, setItems] = useState<ToastItem[]>([]);

  const toast = useCallback<ToastContextValue["toast"]>(
    (message, opts) => {
      const id = Date.now() + Math.random();
      const item: ToastItem = {
        id,
        message,
        variant: opts?.variant ?? "ok",
        icon: opts?.icon,
      };
      setItems((prev) => [...prev, item]);
      setTimeout(() => {
        setItems((prev) => prev.filter((t) => t.id !== id));
      }, duration);
    },
    [duration],
  );

  const value = useMemo(() => ({ toast }), [toast]);

  return (
    <ToastContext.Provider value={value}>
      {children}
      <ToastViewport items={items} />
    </ToastContext.Provider>
  );
}

/**
 * ToastViewport — the `#hs-toasts` stack. Exported standalone so a host can render a
 * controlled toast list without the provider/hook if it manages its own state.
 */
export function ToastViewport({ items }: { items: ToastItem[] }) {
  return (
    <div id="hs-toasts">
      {items.map((t) => {
        const variantClass = t.variant !== "default" ? ` ${t.variant}` : "";
        return (
          <div key={t.id} className={`hs-toast in${variantClass}`} role="status">
            {t.icon != null ? <span className="tic">{t.icon}</span> : null}
            <span>{t.message}</span>
          </div>
        );
      })}
    </div>
  );
}
