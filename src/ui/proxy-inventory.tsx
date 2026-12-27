import { useContext, useEffect, useState } from "react";
import type { CommandData, Proxy } from "../shared/types";
import { ClientContext, query } from "./client";
import { usePagedCommand } from "./use-paged-command";

// The workspace contains the newest 500 entries. Only fetch the remainder
// when requested or when inspecting a profile outside that summary. The stream
// refreshes the summary even for changes to an older proxy.
export function useProxyInventory(summary: Proxy[], total: number, selectedId?: string) {
  const [expanded, setExpanded] = useState(false);
  const missing = !!selectedId && !summary.some((item) => item.id === selectedId);
  const truncated = total > summary.length;
  const load = truncated && (expanded || missing);
  const client = useContext(ClientContext);
  const subscribe = client?.subscribeEvent;
  const [changes, setChanges] = useState(0);
  useEffect(() => {
    if (!load || !subscribe) return;
    return subscribe((event) => {
      if (
        event.type === "reset" ||
        (event.type === "state" &&
          typeof event.data.command === "string" &&
          event.data.command.startsWith("proxy."))
      ) {
        setChanges((n) => n + 1);
      }
    });
  }, [load, subscribe]);
  // During stream outages the workspace polls. Until then an unrelated
  // browser action should never trigger a read of the full inventory.
  const revision = client?.streamHealthy ? `${total}:${changes}` : summary;
  const { items, loading, loadError, retry } = usePagedCommand<Proxy>(
    async (input, signal) => {
      if (!load) return { items: [], nextCursor: "" };
      const result = await query({ type: "proxy.list", ...input, omitState: true }, signal);
      if (!result.data.proxies) throw new Error("The service returned no saved proxies.");
      return result.data.proxies;
    },
    load ? revision : "",
    "Saved proxies could not be loaded.",
    undefined,
    load ? total : 0,
  );
  const error = load ? loadError : "";
  return {
    proxies: load && !error && items.length ? items : summary,
    truncated: truncated && !load,
    loading: load && loading,
    error,
    retry,
    loadAll: () => setExpanded(true),
  };
}

function currentCheck(proxy: Proxy) {
  return proxy.lastCheck?.revision === proxy.revision ? proxy.lastCheck : null;
}

// Keep recommendations tied to the connection and the route observation
// that produced them. The same proxy can be checked by another client.
export function sameObservation(a: Proxy | undefined, b: Proxy | undefined) {
  const first = a && currentCheck(a);
  const other = b && currentCheck(b);
  return (
    !!first &&
    !!other &&
    a?.id === b?.id &&
    a?.revision === b?.revision &&
    !first.error &&
    !other.error &&
    first.checkedAt === other.checkedAt &&
    first.exitIp === other.exitIp &&
    first.country === other.country &&
    first.timezone === other.timezone
  );
}

export type ProxySuggestions = Pick<CommandData, "proxy" | "suggestions">;

export function suggestionsFor(proxy?: Proxy, entry?: ProxySuggestions) {
  return sameObservation(proxy, entry?.proxy) ? entry?.suggestions : undefined;
}

export function ExitComparison({ proxy, expected }: { proxy: Proxy; expected: string }) {
  const check = currentCheck(proxy);
  if (!check) return <span className="muted">Not checked</span>;
  if (check.error || !check.exitIp) return <span className="error-text">Check failed</span>;
  const matches = check.exitIp === expected;
  return (
    <span className={matches ? "muted" : "error-text"}>
      {matches ? "Last check matched" : "Last check differed"}
    </span>
  );
}

export function ExitObservation({
  proxy,
  expected,
  draft = false,
}: {
  proxy: Proxy;
  expected?: string;
  draft?: boolean;
}) {
  const check = currentCheck(proxy);
  if (!check) return null;
  // Let the service canonicalize IPv6 before declaring two spellings different.
  const comparable =
    !draft ||
    expected === check.exitIp ||
    (expected &&
      /^(?:[0-9]{1,3}\.){3}[0-9]{1,3}$/.test(expected) &&
      expected.split(".").every((part) => Number(part) <= 255 && String(Number(part)) === part));
  return (
    <div className="exit-observation" role={check.error ? "alert" : "status"}>
      {check.error ? (
        <span className="error-text">Check failed · {check.error}</span>
      ) : (
        <>
          Observed <strong>{check.exitIp}</strong>
          {expected &&
            (comparable ? (
              <ExitComparison proxy={proxy} expected={expected} />
            ) : (
              <span className="muted">Save to compare this address</span>
            ))}
        </>
      )}
      <small>{new Date(check.checkedAt).toLocaleString()} · One request</small>
    </div>
  );
}
