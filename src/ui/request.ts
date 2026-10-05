export class ApiError extends Error {
  constructor(
    message: string,
    readonly code?: string,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

export async function requestJson<T>(
  path: string,
  init: RequestInit = {},
  errors: { fallback?: string } = {},
): Promise<T> {
  const headers = new Headers(init.headers);
  if (init.body && !(init.body instanceof FormData) && !headers.has("Content-Type"))
    headers.set("Content-Type", "application/json");
  const response = await fetch(path, {
    credentials: "include",
    cache: "no-store",
    ...init,
    headers,
  });
  const data = await response.json().catch(() => {
    throw new ApiError(`The service returned an unreadable response (${response.status}).`);
  });
  if (!response.ok) {
    const fallback = errors.fallback ?? `The request failed (${response.status}).`;
    throw new ApiError(data.error?.message || fallback, data.error?.code);
  }
  return data as T;
}

export function postJson<T>(path: string, body: unknown): Promise<T> {
  return requestJson<T>(path, { method: "POST", body: JSON.stringify(body) });
}
