import type { ErrorEnvelope, SuccessEnvelope } from '@workorders/shared';

const BASE = (import.meta.env.VITE_API_URL as string | undefined) ?? '/api/v1';

export class ApiError extends Error {
  constructor(message: string, public code = 'INTERNAL', public status = 500) {
    super(message);
  }
}

let refreshing: Promise<boolean> | null = null;

async function parse<T>(res: Response): Promise<T> {
  if (res.status === 204) return undefined as T;
  const body = await res.json().catch(() => null);
  if (!res.ok) {
    const e = body as ErrorEnvelope | null;
    throw new ApiError(e?.error?.message ?? 'Request failed', e?.error?.code ?? 'INTERNAL', res.status);
  }
  const env = body as SuccessEnvelope<T> | null;
  if (!env?.success) throw new ApiError('Invalid response', 'INTERNAL', res.status);
  return env.data;
}

async function req<T>(path: string, init: RequestInit, retried = false): Promise<T> {
  try {
    const res = await fetch(`${BASE}${path}`, {
      credentials: 'include',
      ...init,
      headers: { 'Content-Type': 'application/json', ...(init.headers ?? {}) },
    });
    return await parse<T>(res);
  } catch (err) {
    if (err instanceof ApiError && err.status === 401 && !path.startsWith('/auth/') && !retried) {
      refreshing ??= fetch(`${BASE}/auth/refresh`, { method: 'POST', credentials: 'include' })
        .then((r) => r.ok)
        .catch(() => false)
        .finally(() => { refreshing = null; });
      if (await refreshing) return req<T>(path, init, true);
    }
    throw err;
  }
}

export const api = {
  get: <T>(p: string) => req<T>(p, { method: 'GET' }),
  post: <T>(p: string, body?: unknown) => req<T>(p, { method: 'POST', body: JSON.stringify(body ?? {}) }),
  patch: <T>(p: string, body: unknown) => req<T>(p, { method: 'PATCH', body: JSON.stringify(body) }),
  del: <T>(p: string, body?: unknown) => req<T>(p, { method: 'DELETE', body: JSON.stringify(body ?? {}) }),
};

export function errMsg(err: unknown): string {
  return err instanceof Error ? err.message : 'Something went wrong';
}
