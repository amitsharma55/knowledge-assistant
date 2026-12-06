// @vitest-environment node
import { describe, it, expect, vi, afterEach } from 'vitest';
import { streamChat, getUsage } from './api';

// A response body that delivers the given strings as separate reads, the way
// SSE frames arrive split across network chunks.
const body = (...reads) => {
  const enc = new TextEncoder();
  return new ReadableStream({
    start(c) {
      for (const r of reads) c.enqueue(enc.encode(r));
      c.close();
    },
  });
};

const collect = async (it) => {
  const out = [];
  for await (const e of it) out.push(e);
  return out;
};

afterEach(() => vi.unstubAllGlobals());

describe('streamChat', () => {
  it('yields one event per SSE frame, reassembling frames split across reads', async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      body: body('event: retrieval\ndata: [{"id":"a"}]\n\nevent: tok', 'en\ndata: "Hel"\n\n', 'event: token\ndata: "lo"\n\nevent: done\ndata: {}\n\n'),
    });
    vi.stubGlobal('fetch', fetchMock);

    const events = await collect(streamChat({ chatId: 'c1', message: 'hi', team: 'coupa' }));

    expect(events).toEqual([
      { type: 'retrieval', data: [{ id: 'a' }] },
      { type: 'token', data: 'Hel' },
      { type: 'token', data: 'lo' },
      { type: 'done', data: {} },
    ]);
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('/v1/chat/messages');
    expect(init.headers['X-Team']).toBe('coupa');
    expect(JSON.parse(init.body)).toEqual({ chatId: 'c1', message: 'hi' });
  });

  it('skips frames with malformed JSON or no data line', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({
      ok: true,
      body: body('event: token\ndata: {bad\n\nevent: ping\n\nevent: token\ndata: "ok"\n\n'),
    }));
    expect(await collect(streamChat({ message: 'hi' }))).toEqual([{ type: 'token', data: 'ok' }]);
  });

  it('throws when the request fails', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, body: null }));
    await expect(collect(streamChat({ message: 'hi' }))).rejects.toThrow('stream failed');
  });
});

describe('review queue api', () => {
  it('listPending GETs the admin endpoint with the team header', async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => [{ id: 'x' }] });
    vi.stubGlobal('fetch', fetchMock);
    const { listPending } = await import('./api');
    const items = await listPending('coupa');
    expect(items).toEqual([{ id: 'x' }]);
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('/v1/admin/pending');
    expect(init.headers['X-Team']).toBe('coupa');
  });

  it('approvePending POSTs to the approve route', async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, text: async () => '' });
    vi.stubGlobal('fetch', fetchMock);
    const { approvePending } = await import('./api');
    await approvePending('abc', 'coupa');
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('/v1/admin/pending/abc/approve');
    expect(init.method).toBe('POST');
  });
});

describe('review queue additions', () => {
  it('rejectPending POSTs the reason as JSON', async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, text: async () => '' });
    vi.stubGlobal('fetch', fetchMock);
    const { rejectPending } = await import('./api');
    await rejectPending('abc', 'coupa', 'dup');
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('/v1/admin/pending/abc/reject');
    expect(init.method).toBe('POST');
    expect(JSON.parse(init.body)).toEqual({ reason: 'dup' });
    expect(init.headers['Content-Type']).toBe('application/json');
  });

  it('getPendingText returns the document text', async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, text: async () => '# a.pdf\n\nbody' });
    vi.stubGlobal('fetch', fetchMock);
    const { getPendingText } = await import('./api');
    expect(await getPendingText('abc', 'coupa')).toBe('# a.pdf\n\nbody');
    expect(fetchMock.mock.calls[0][0]).toBe('/v1/admin/pending/abc/text');
  });

  it('listMyUploads GETs the caller\'s submissions for the team', async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => [{ id: 'x' }] });
    vi.stubGlobal('fetch', fetchMock);
    const { listMyUploads } = await import('./api');
    expect(await listMyUploads('coupa')).toEqual([{ id: 'x' }]);
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('/v1/uploads/mine');
    expect(init.headers['X-Team']).toBe('coupa');
  });
});

describe('uploadFile', () => {
  it('sends the reviewer note with a KB submission', async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ status: 'pending_review' }) });
    vi.stubGlobal('fetch', fetchMock);
    const { uploadFile } = await import('./api');
    await uploadFile(new Blob(['x']), '', true, 'coupa', 'Zebra steps');
    const fd = fetchMock.mock.calls[0][1].body;
    expect(fd.get('persist')).toBe('true');
    expect(fd.get('note')).toBe('Zebra steps');
  });
});

describe('getUsage', () => {
  it('sends only the params that are set, with the team header', async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ enabled: false }) });
    vi.stubGlobal('fetch', fetchMock);
    const out = await getUsage('star', { from: '2026-12-01', to: '', groupBy: 'month', team: 'all' });
    expect(out).toEqual({ enabled: false });
    const [url, opts] = fetchMock.mock.calls[0];
    expect(url).toBe('/v1/admin/usage?from=2026-12-01&groupBy=month&team=all');
    expect(opts.headers['X-Team']).toBe('star');
  });

  it('throws on a non-OK response', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, text: async () => 'admin access required' }));
    await expect(getUsage('star')).rejects.toThrow('admin access required');
  });
});
