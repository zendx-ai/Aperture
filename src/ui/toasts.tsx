import { Check, AlertCircle, X } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import type { Profile } from "../shared/types";
import { useClient } from "./client";

type Toast = {
  id: number;
  kind: "success" | "error";
  message: string;
  restore?: Pick<Profile, "id" | "trashedAt">;
};

export function useToasts() {
  const [toasts, setToasts] = useState<Toast[]>([]);
  const toastId = useRef(0);
  const dismiss = useCallback((id: number) => {
    setToasts((current) => current.filter((toast) => toast.id !== id));
  }, []);
  const notify = useCallback(
    (message: string, kind: Toast["kind"] = "success", restore?: Toast["restore"]) => {
      const id = ++toastId.current;
      const held = new Set(
        Array.from(
          document.querySelectorAll<HTMLElement>("[data-toast-id]:is(:hover,:focus-within)"),
          (element) => Number(element.dataset.toastId),
        ),
      );
      setToasts((current) => [
        ...current.filter((toast, i) => i >= current.length - 2 || held.has(toast.id)),
        { id, message, kind, restore },
      ]);
    },
    [],
  );
  return { toasts, dismiss, notify };
}

export function ToastNotice({
  toast,
  dismiss,
  selectProfile,
}: {
  toast: Toast;
  dismiss: (id: number) => void;
  selectProfile: (id: string) => void;
}) {
  const { state, execute, pendingTarget } = useClient();
  const [hover, setHover] = useState(false);
  const [focus, setFocus] = useState(false);

  useEffect(() => {
    if (hover || focus) return;
    const timer = setTimeout(
      () => dismiss(toast.id),
      toast.kind === "error" || toast.restore ? 12000 : 6000,
    );
    return () => clearTimeout(timer);
  }, [toast, dismiss, focus, hover]);
  const { restore } = toast;
  const profile =
    restore?.trashedAt &&
    state?.profiles.find(
      (p) => p.id === restore.id && p.trashedAt === restore.trashedAt && !p.purging,
    );
  return (
    <div
      data-toast-id={toast.id}
      onMouseEnter={() => setHover(true)}
      onMouseLeave={() => setHover(false)}
      onFocus={() => setFocus(true)}
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget)) setFocus(false);
      }}
      className={`toast ${toast.kind}`}
      role={toast.kind === "error" ? "alert" : "status"}
    >
      {toast.kind === "success" ? <Check size={17} /> : <AlertCircle size={17} />}
      <span>{toast.message}</span>
      {profile && (
        <button
          type="button"
          className="text-button"
          aria-label={`Restore ${profile.name} from Trash`}
          disabled={pendingTarget({ profileId: profile.id })}
          onClick={async () => {
            const result = await execute(
              { type: "profile.restore", profileId: profile.id },
              { success: `Restored ${profile.name}. Unattended writes are off.` },
            );
            if (result?.data.profile) {
              dismiss(toast.id);
              selectProfile(result.data.profile.id);
            }
          }}
        >
          Restore
        </button>
      )}
      <button aria-label="Dismiss notification" onClick={() => dismiss(toast.id)}>
        <X size={15} />
      </button>
    </div>
  );
}
