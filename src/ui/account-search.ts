import { useEffect, useReducer, useState } from "react";
import { query, useClient } from "./client";
import { ApiError } from "./request";

type SearchResult = {
  term: string;
  revision: number;
  platforms: ReadonlyMap<string, string>;
  notice?: string;
  failed?: boolean;
};

const empty: ReadonlyMap<string, string> = new Map();

// Keep the local username or email out of URLs, profile objects and preferences.
// The human search response contains only the matching profiles and platforms.
export function useAccountSearch(value: string) {
  const { subscribeEvent } = useClient();
  const term = value.trim();
  const [revision, retry] = useReducer((n: number) => n + 1, 0);
  const [result, setResult] = useState<SearchResult>();

  useEffect(() => {
    if (!term) {
      setResult(undefined);
      return;
    }
    const controller = new AbortController();
    const { signal } = controller;
    const unsubscribe = subscribeEvent((event) => {
      if (
        event.type === "reset" ||
        (event.type === "bulk" && event.data.action === "trash") ||
        (event.type === "state" &&
          [
            "account.save",
            "account.remove",
            "profile.restore",
            "profile.trash",
            "profile.delete",
            "profile.update",
          ].includes(String(event.data.command)))
      )
        retry();
    });
    const timer = setTimeout(async () => {
      try {
        const { data } = await query(
          { type: "account.find", input: { query: term }, omitState: true },
          signal,
        );
        if (signal.aborted) return;
        const matches = data.accountMatches;
        if (!matches) throw new Error("No account search result");
        setResult({
          term,
          revision,
          platforms: new Map(matches.items.map((match) => [match.profileId, match.platform])),
          notice: matches.truncated
            ? `Showing the first ${matches.items.length} of ${matches.total} account matches. Refine your search.`
            : undefined,
        });
      } catch (error) {
        if (signal.aborted) return;
        const unreadable = error instanceof ApiError && error.code === "account_data_unreadable";
        setResult({
          term,
          revision,
          platforms: empty,
          notice: unreadable
            ? "A saved account list is unreadable. Restore the workspace from a trusted backup to search accounts."
            : "Account search unavailable.",
          failed: !unreadable,
        });
      }
    }, 180);
    return () => {
      clearTimeout(timer);
      controller.abort();
      unsubscribe();
    };
  }, [term, revision, subscribeEvent]);

  const current = result?.term === term && result.revision === revision ? result : undefined;
  return {
    platforms: current?.platforms ?? empty,
    loading: !!term && !current,
    notice: current?.notice,
    retry: current?.failed ? retry : undefined,
  };
}
