export type ResourcePage<T> = { items: T[]; nextCursor: string };

export async function readLoadedPages<T>(
  read: (
    input: { cursor?: string; limit: number },
    signal: AbortSignal,
  ) => Promise<ResourcePage<T>>,
  loaded: number,
  signal: AbortSignal,
): Promise<ResourcePage<T>> {
  const items: T[] = [];
  let cursor: string | undefined;
  do {
    const page = await read({ cursor, limit: Math.min(500, loaded - items.length) }, signal);
    signal.throwIfAborted();
    items.push(...page.items);
    if (!page.nextCursor || items.length >= loaded) return { items, nextCursor: page.nextCursor };
    if (!page.items.length || page.nextCursor === cursor)
      throw new Error("The service returned a repeated page cursor. Retry loading.");
    cursor = page.nextCursor;
  } while (!signal.aborted);
  signal.throwIfAborted();
  return { items, nextCursor: "" };
}
