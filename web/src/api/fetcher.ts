/**
 * Details of a failed API request, used to build an `ApiError`.
 */
interface ApiErrorDetails {
  /** HTTP method, for example `GET`. */
  method: string;
  /** Request URL, for example `/api/v1/reference/states`. */
  url: string;
  /** HTTP status code, or `0` when no response arrived. */
  status: number;
  /** Response body: parsed JSON, plain text, or `null` when there was none. */
  body: unknown;
  /** The original error when the request or body read failed. */
  cause?: unknown;
}

/**
 * Error thrown by every generated API call that fails.
 *
 * A request fails when the API answers outside the 2xx range, or when no response
 * arrives at all (the API is down or the network failed), which has status `0`.
 */
export class ApiError extends Error {
  readonly method: string;
  readonly url: string;
  readonly status: number;
  readonly body: unknown;

  constructor({ method, url, status, body, cause }: ApiErrorDetails) {
    const reason =
      status === 0 ? "failed before a response arrived" : `failed with status ${status}`;
    super(`${method} ${url} ${reason}`, { cause });
    this.name = "ApiError";
    this.method = method;
    this.url = url;
    this.status = status;
    this.body = body;
  }
}

/**
 * Error type Orval uses for every generated hook.
 *
 * Orval passes each endpoint's error schema as `_Error`. It is not
 * used, because `customFetch` always throws `ApiError`.
 */
export type ErrorType<_Error> = ApiError;

/**
 * Parse a response body as JSON, falling back to the raw text.
 *
 * FastAPI answers in JSON, but a proxy or server in front of it can answer
 * with an HTML or plain-text error page.
 */
function parseBody(text: string): unknown {
  if (text === "") {
    return null;
  }
  try {
    return JSON.parse(text);
  } catch {
    return text;
  }
}

type TokenProvider = () => Promise<string | null>;

let activeSession:
  | { getToken: TokenProvider; controller: AbortController; onDenied?: () => void }
  | undefined;

export function setSessionTokenProvider(
  getToken: TokenProvider,
  onDenied?: () => void,
): () => void {
  activeSession?.controller.abort();
  const session = { getToken, onDenied, controller: new AbortController() };
  activeSession = session;
  return () => {
    if (activeSession === session) activeSession = undefined;
    session.controller.abort();
  };
}

export async function atlasFetch(url: string, options: RequestInit): Promise<Response> {
  const target = new URL(url, document.baseURI);
  const headers = new Headers(options.headers);
  if (target.origin !== window.location.origin || !target.pathname.startsWith("/api/")) {
    headers.delete("Authorization");
    return fetch(url, { ...options, headers, credentials: "omit" });
  }

  const session = activeSession;
  let signal = options.signal;
  if (session) {
    signal = signal
      ? AbortSignal.any([signal, session.controller.signal])
      : session.controller.signal;
    const token = await session.getToken();
    signal.throwIfAborted();
    if (token) headers.set("Authorization", `Bearer ${token}`);
    else headers.delete("Authorization");
  } else if (!headers.has("Authorization")) {
    return fetch(url, options);
  }

  // Use the checked destination even if the document base changed during token lookup.
  const response = await fetch(target.href, { ...options, signal, headers, redirect: "error" });
  if (
    session &&
    session === activeSession &&
    (response.status === 401 || response.status === 403)
  ) {
    session.onDenied?.();
  }
  return response;
}

/**
 * Fetch function used by every generated API call.
 *
 * Returns Orval’s response shape, including the unconsumed stream for NDJSON. Throws an
 * `ApiError` when the response is not 2xx or no response arrives, so TanStack
 * Query puts the query or mutation into its error state. A cancelled request's
 * abort error is rethrown unless a session denial has already arrived.
 */
export const customFetch = async <T>(url: string, options: RequestInit): Promise<T> => {
  const method = (options.method ?? "GET").toUpperCase();

  let response: Response;
  try {
    // Orval serializes JSON bodies. Apply the default after constructing
    // Headers to retain repeated tuples and case-insensitive overrides.
    const headers = new Headers(options.headers);
    if (typeof options.body === "string" && !headers.has("Content-Type")) {
      headers.set("Content-Type", "application/json");
    }
    response = await atlasFetch(url, { ...options, headers });
  } catch (error) {
    if (options.signal?.aborted) {
      throw error;
    }
    throw new ApiError({ method, url, status: 0, body: null, cause: error });
  }

  if (
    response.ok &&
    response.headers.get("content-type")?.split(";")[0].trim().toLowerCase() ===
      "application/x-ndjson"
  ) {
    return { stream: response, status: response.status, headers: response.headers } as T;
  }
  let text: string;
  try {
    text = [204, 205, 304].includes(response.status) ? "" : await response.text();
  } catch (cause) {
    // Clearing the denied session also aborts this response's pending body.
    // Preserve the authoritative status already delivered in the headers.
    if (response.status === 401 || response.status === 403) {
      throw new ApiError({ method, url, status: response.status, body: null, cause });
    }
    if (options.signal?.aborted || (cause instanceof DOMException && cause.name === "AbortError"))
      throw cause;
    throw new ApiError({ method, url, status: response.status, body: null, cause });
  }
  const body = parseBody(text);

  if (!response.ok) {
    throw new ApiError({ method, url, status: response.status, body });
  }

  return { data: body, status: response.status, headers: response.headers } as T;
};
