import { useEffect, type DependencyList, type KeyboardEvent, type ReactNode } from "react";
import { Copy } from "lucide-react";
import type { Session } from "../shared/types";

export function bytes(value: number) {
  return value < 1024
    ? `${value} B`
    : value < 1048576
      ? `${(value / 1024).toFixed(1)} KB`
      : `${(value / 1048576).toFixed(1)} MB`;
}

export function pageLabel(value: string) {
  return URL.parse(value)?.hostname || value;
}

export function occupied(session: Session) {
  return (
    session.status === "running" || session.status === "starting" || session.cleanupPending === true
  );
}

export function errorMessage(error: unknown, fallback: string) {
  return error instanceof Error ? error.message : fallback;
}

export function download(data: Blob | string, name: string, attach = false) {
  const url = data instanceof Blob ? URL.createObjectURL(data) : data;
  const link = document.createElement("a");
  link.href = url;
  link.download = name;
  if (attach) document.body.append(link);
  link.click();
  if (attach) link.remove();
  if (data instanceof Blob) setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export function moveTab<T extends string>(
  event: KeyboardEvent<HTMLElement>,
  tabs: readonly T[],
  current: T,
  select: (tab: T) => void,
  prefix: string,
  homeEnd = false,
) {
  const index = tabs.indexOf(current);
  const next =
    event.key === "ArrowRight"
      ? (index + 1) % tabs.length
      : event.key === "ArrowLeft"
        ? (index + tabs.length - 1) % tabs.length
        : homeEnd && event.key === "Home"
          ? 0
          : homeEnd && event.key === "End"
            ? tabs.length - 1
            : -1;
  if (next < 0) return;
  event.preventDefault();
  select(tabs[next]);
  document.getElementById(`${prefix}${tabs[next]}`)?.focus();
}

export function Row({
  label,
  children,
  className,
}: {
  label: string;
  children: ReactNode;
  className?: string;
}) {
  return (
    <div>
      <dt>{label}</dt>
      <dd className={className}>{children}</dd>
    </div>
  );
}

export function CodeBlock({
  label,
  copyLabel,
  value,
  onCopy,
}: {
  label: string;
  copyLabel: string;
  value: string;
  onCopy: () => void;
}) {
  return (
    <div className="code-block">
      <div>
        <span>{label}</span>
        <button className="icon-button" aria-label={copyLabel} onClick={onCopy}>
          <Copy size={14} />
        </button>
      </div>
      <pre>{value}</pre>
    </div>
  );
}

export function PageButtons({
  hasPrevious,
  next,
  onFirst,
  onNext,
  className = "button secondary",
  firstLabel = "First page",
  nextLabel = "Next page",
}: {
  hasPrevious: boolean;
  next?: string;
  onFirst: () => void;
  onNext: (cursor: string) => void;
  className?: string;
  firstLabel?: string;
  nextLabel?: string;
}) {
  return (
    (hasPrevious || next) && (
      <div className="task-actions">
        <button className={className} disabled={!hasPrevious} onClick={onFirst}>
          {firstLabel}
        </button>
        <button className={className} disabled={!next} onClick={() => next && onNext(next)}>
          {nextLabel}
        </button>
      </div>
    )
  );
}

export function usePoll(
  load: (signal: AbortSignal) => Promise<void>,
  ms: number,
  deps: DependencyList,
  options: {
    cadence?: "interval" | "settled";
    pauseWhenHidden?: boolean;
    resetOnVisible?: boolean;
    enabled?: boolean;
  } = {},
) {
  useEffect(() => {
    if (options.enabled === false) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    let running = false;
    const run = async () => {
      if (running || controller.signal.aborted) return;
      running = true;
      try {
        await load(controller.signal);
      } finally {
        running = false;
      }
    };
    const tick = async () => {
      if (controller.signal.aborted) return;
      if (document.hidden && options.pauseWhenHidden) return;
      try {
        if (!document.hidden) await run();
      } finally {
        if (!controller.signal.aborted && options.cadence !== "interval")
          timer = setTimeout(() => void tick(), ms);
      }
    };
    const visible = () => {
      if (document.hidden) return;
      if (options.resetOnVisible) {
        clearTimeout(timer);
        if (!running) void tick();
      } else void run();
    };
    if (options.cadence === "interval") {
      void run();
      timer = setInterval(() => {
        if (!document.hidden) void run();
      }, ms);
    } else void tick();
    document.addEventListener("visibilitychange", visible);
    return () => {
      controller.abort();
      clearTimeout(timer);
      clearInterval(timer);
      document.removeEventListener("visibilitychange", visible);
    };
  }, deps);
}
