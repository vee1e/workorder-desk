import { describe, it, expect, vi, afterEach } from 'vitest';
import { api, ApiError } from './api';

afterEach(() => vi.restoreAllMocks());

describe('api client', () => {
  it('unwraps success envelopes', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ success: true, data: { ok: true } }), { status: 200 }),
    ));
    expect(await api.get<{ ok: boolean }>('/health')).toEqual({ ok: true });
  });

  it('throws ApiError on error envelopes', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ success: false, error: { code: 'NOT_FOUND', message: 'missing' }, requestId: 'r1' }), { status: 404 }),
    ));
    await expect(api.get('/work-orders/1')).rejects.toBeInstanceOf(ApiError);
  });
});
