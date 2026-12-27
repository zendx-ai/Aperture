import type { Blocker } from "../shared/types.js";

export class ApiError extends Error {
  readonly code?: string;
  readonly definiteResponse: boolean;
  readonly operationId?: string;
  readonly blockers?: Blocker[];
  readonly field?: string;

  constructor(
    message: string,
    code?: string,
    definiteResponse = false,
    operationId?: string,
    blockers?: Blocker[],
    field?: string,
  ) {
    super(message);
    this.code = code;
    this.definiteResponse = definiteResponse;
    this.operationId = operationId;
    this.blockers = blockers;
    this.field = field;
    this.name = "ApiError";
  }
}

export async function requestJson<T>(
  path: string,
  init: RequestInit = {},
  errors: {
    fallback?: string;
    timeoutMs?: number;
    timeoutMessage?: string;
    kind?: "command" | "read";
  } = {},
): Promise<T> {
  const headers = new Headers(init.headers);
  if (init.body && !(init.body instanceof FormData) && !headers.has("Content-Type"))
    headers.set("Content-Type", "application/json");
  const timeout = new AbortController();
  const command =
    errors.kind === "command" ||
    (errors.kind !== "read" && new URL(path, "http://localhost").pathname === "/api/command");
  const timer = command ? undefined : setTimeout(() => timeout.abort(), errors.timeoutMs ?? 30_000);
  try {
    const response = await fetch(path, {
      credentials: "include",
      cache: "no-store",
      ...init,
      headers,
      signal: command
        ? undefined
        : init.signal
          ? AbortSignal.any([init.signal, timeout.signal])
          : timeout.signal,
    });
    const data = await response.json().catch(() => {
      throw new ApiError(`The service returned an unreadable response (${response.status}).`);
    });
    if (!response.ok) {
      const fallback = errors.fallback ?? `The request failed (${response.status}).`;
      const mismatch = data.error?.details?.proxyIpMismatch;
      const message = mismatch
        ? `Expected ${mismatch.expected}, observed ${mismatch.observed}. Review this connection in Proxies.`
        : data.error?.message;
      throw new ApiError(
        data.error?.code === "request_in_progress"
          ? "Still working. Retry the same action to check its outcome."
          : message || fallback,
        data.error?.code,
        data.error?.code !== "request_in_progress",
        data.error?.operationId,
        Array.isArray(data.error?.details?.blockers)
          ? (data.error.details.blockers as Blocker[])
          : undefined,
        data.error?.details?.field,
      );
    }
    return data as T;
  } catch (error) {
    if (timeout.signal.aborted && !init.signal?.aborted)
      throw new ApiError(
        errors.timeoutMessage ??
          "The request timed out. Its outcome is unknown. Check Activity before retrying.",
      );
    throw error;
  } finally {
    clearTimeout(timer);
  }
}

export function postJson<T>(path: string, body: unknown): Promise<T> {
  return requestJson<T>(path, { method: "POST", body: JSON.stringify(body) });
}
