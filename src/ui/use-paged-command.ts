import { useContext, useEffect, useRef, useState } from "react";
import { ClientContext } from "./client";
import { errorMessage } from "./common";
import { readLoadedPages, type ResourcePage } from "./paged-command";

export function usePagedCommand<T extends { id: string }>(
  read: (
    input: { cursor?: string; limit: number },
    signal: AbortSignal,
  ) => Promise<ResourcePage<T>>,
  revision: string | readonly T[],
  fallback: string,
  newestFirstTotal?: number,
  minimumLimit = 0,
) {
  const [items, setItems] = useState<T[]>([]);
  const loaded = useRef(0);
  const previousTotal = useRef(newestFirstTotal);
  const [requested, setLimit] = useState(100);
  const limit = Math.max(requested, minimumLimit);
  const [nextCursor, setNextCursor] = useState("");
  const [settledLimit, setSettledLimit] = useState(0);
  const [loadError, setLoadError] = useState("");
  const [reload, setReload] = useState(0);
  const client = useContext(ClientContext);
  const active = useRef<AbortController | null>(null);
  const refreshPending = useRef(false);
  const latest = useRef({ read, limit, newestFirstTotal });
  useEffect(() => () => active.current?.abort(), []);
  useEffect(() => {
    if (!client) return;
    return client.subscribeEvent((event) => {
      if (event.type !== "reset") return;
      active.current?.abort();
      active.current = null;
      setItems([]);
      loaded.current = 0;
      previousTotal.current = undefined;
      setSettledLimit(0);
      setLoadError("");
      setLimit(100);
      setNextCursor("");
      setReload((value) => value + 1);
    });
  }, [client]);
  useEffect(() => {
    latest.current = { read, limit, newestFirstTotal };
    refreshPending.current = true;
    // Polls and stream updates can arrive faster than a multi-page refresh.
    // Finish that read and coalesce updates into one follow-up read; restarting
    // on every revision can otherwise leave the loaded rows stale forever.
    if (active.current && !active.current.signal.aborted) return;
    const controller = new AbortController();
    active.current = controller;
    const { signal } = controller;
    void (async () => {
      try {
        do {
          refreshPending.current = false;
          const request = latest.current;
          // When Activity prepends rows, keep the prior tail in view while
          // fetching at most one extra page of live additions per refresh.
          const added =
            request.newestFirstTotal !== undefined && previousTotal.current !== undefined
              ? Math.min(100, Math.max(0, request.newestFirstTotal - previousTotal.current))
              : 0;
          try {
            const page = await readLoadedPages(
              request.read,
              Math.max(request.limit, loaded.current + added),
              signal,
            );
            if (signal.aborted) return;
            // Each read starts at the head. Replace the prefix, including when
            // there is a cursor, so deleted history cannot survive a refresh.
            const next = [...new Map(page.items.map((item) => [item.id, item])).values()];
            previousTotal.current = request.newestFirstTotal;
            loaded.current = next.length;
            setItems(next);
            setNextCursor(page.nextCursor);
            setLoadError("");
          } catch (error) {
            if (signal.aborted) return;
            setLoadError(errorMessage(error, fallback));
          }
          setSettledLimit(request.limit);
        } while (refreshPending.current && !signal.aborted);
      } finally {
        if (active.current === controller) active.current = null;
      }
    })();
  }, [revision, limit, reload, newestFirstTotal]);
  return {
    items,
    nextCursor,
    loading: settledLimit < limit,
    loadError,
    loadMore: () => setLimit(Math.max(limit, loaded.current) + 100),
    retry: () => {
      setSettledLimit(0);
      setReload((value) => value + 1);
    },
  };
}
