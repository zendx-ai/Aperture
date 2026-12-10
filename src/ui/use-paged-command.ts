import { useContext, useEffect, useRef, useState } from "react";
import { ClientContext } from "./client";
import { errorMessage } from "./common";
import { readLoadedPages, type ResourcePage } from "./paged-command";

export function usePagedCommand<T extends { id: string }>(
  read: (
    input: { cursor?: string; limit: number },
    signal: AbortSignal,
  ) => Promise<ResourcePage<T>>,
  revision: string,
  fallback: string,
) {
  const [items, setItems] = useState<T[]>([]);
  const loaded = useRef(100);
  const [limit, setLimit] = useState(100);
  const [nextCursor, setNextCursor] = useState("");
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [reload, setReload] = useState(0);
  const client = useContext(ClientContext);
  useEffect(() => {
    if (!client) return;
    return client.subscribeEvent((event) => {
      if (event.type !== "reset") return;
      setItems([]);
      loaded.current = 100;
      setLimit(100);
      setNextCursor("");
      setReload((value) => value + 1);
    });
  }, [client]);
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setLoading(true);
    void (async () => {
      try {
        const page = await readLoadedPages(read, Math.max(limit, loaded.current), signal);
        if (signal.aborted) return;
        setItems((current) => {
          const next = [
            ...new Map([...current, ...page.items].map((item) => [item.id, item])).values(),
          ];
          loaded.current = next.length;
          return next;
        });
        setNextCursor(page.nextCursor);
        setLoadError("");
      } catch (error) {
        if (!signal.aborted) setLoadError(errorMessage(error, fallback));
      } finally {
        if (!signal.aborted) setLoading(false);
      }
    })();
    return () => controller.abort();
  }, [revision, limit, reload]);
  return {
    items,
    nextCursor,
    loading,
    loadError,
    loadMore: () => setLimit(Math.max(limit, loaded.current) + 100),
    retry: () => setReload((value) => value + 1),
  };
}
