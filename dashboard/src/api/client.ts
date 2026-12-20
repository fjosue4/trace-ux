export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

export async function requestResponse(path: string, init?: RequestInit): Promise<Response> {
  const res = await fetch(path, {
    credentials: 'same-origin',
    ...init,
    headers: {
      // JSON is the default for bodies, but a caller sending binary (the widget
      // icon upload) supplies its own Content-Type and must win.
      ...(init?.body ? { 'Content-Type': 'application/json' } : {}),
      // A hidden tab that keeps polling is not someone using TraceUX; the
      // server leaves these requests out of the team's "last seen".
      ...(document.visibilityState === 'hidden' ? { 'X-TraceUX-Background': '1' } : {}),
      ...init?.headers,
    },
  });
  if (res.status === 401) {
    throw new ApiError(401, 'unauthorized');
  }
  if (!res.ok) {
    let msg = `request failed (${res.status})`;
    try {
      const body = await res.json();
      if (body?.error) msg = body.error;
    } catch {
      /* non-JSON error body */
    }
    throw new ApiError(res.status, msg);
  }
  return res;
}

export async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await requestResponse(path, init);
  return res.json() as Promise<T>;
}
