import { afterEach, describe, expect, it, vi } from 'vitest';
import { detectRecipientId } from '../main';
import { DEFAULT_SETTINGS, loadSettings, pairWithCompanion, saveSettings } from './settings';

describe('settings persistence', () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('saves and loads settings including recipientId through bridge localStorage', async () => {
    const map = new Map<string, string>();
    const bridge = {
      setLocalStorage: vi.fn(async (k: string, v: string) => {
        map.set(k, v);
        return true;
      }),
      getLocalStorage: vi.fn(async (k: string) => map.get(k) ?? ''),
    };
    const next = { ...DEFAULT_SETTINGS, username: 'alice', voiceSendMode: 'instant' as const, recipientId: '42' };
    await saveSettings(bridge, next);
    const loaded = await loadSettings(bridge);
    expect(loaded.username).toBe('alice');
    expect(loaded.voiceSendMode).toBe('instant');
    expect(loaded.recipientId).toBe('42');
  });

  it('defaults voiceSendMode to confirm and falls back on empty or corrupt storage', async () => {
    expect(DEFAULT_SETTINGS.voiceSendMode).toBe('confirm');
    const emptyBridge = {
      setLocalStorage: vi.fn(async () => true),
      getLocalStorage: vi.fn(async () => ''),
    };
    expect(await loadSettings(emptyBridge)).toEqual(DEFAULT_SETTINGS);

    const corruptBridge = {
      setLocalStorage: vi.fn(async () => true),
      getLocalStorage: vi.fn(async () => '{not-json'),
    };
    expect(await loadSettings(corruptBridge)).toEqual(DEFAULT_SETTINGS);
  });

  it('pairs with companion, sends recipientId and Bearer token when present, and returns pairToken', async () => {
    const fetchMock = vi.fn(async (_url: string, _init?: RequestInit) =>
      new Response(JSON.stringify({ pairToken: 'tok-123' }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    vi.stubGlobal('fetch', fetchMock);
    const token = await pairWithCompanion({
      ...DEFAULT_SETTINGS,
      companionUrl: 'https://irc.example.com/',
      sojuWsUrl: 'wss://irc.example.com/ws',
      username: 'alice',
      password: 'secret',
      pinnedChannels: ['#even'],
      recipientId: 'uid-99',
      pairToken: 'existing-tok',
    });
    expect(token).toBe('tok-123');
    expect(fetchMock).toHaveBeenCalledWith(
      'https://irc.example.com/api/pair',
      expect.objectContaining({
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          Authorization: 'Bearer existing-tok',
        },
      }),
    );
    const body = JSON.parse((fetchMock.mock.calls[0][1] as RequestInit).body as string);
    expect(body.recipientId).toBe('uid-99');
  });

  it('aborts pairWithCompanion after 15s timeout', async () => {
    vi.useFakeTimers();
    const fetchMock = vi.fn((_url: string, init?: RequestInit) => {
      return new Promise<Response>((_resolve, reject) => {
        init?.signal?.addEventListener('abort', () => {
          reject(new DOMException('The operation was aborted', 'AbortError'));
        });
      });
    });
    vi.stubGlobal('fetch', fetchMock);

    const pending = pairWithCompanion({
      ...DEFAULT_SETTINGS,
      companionUrl: 'https://irc.example.com',
    });
    const assertion = expect(pending).rejects.toThrow();
    await vi.advanceTimersByTimeAsync(15_000);
    await assertion;
  });

  it('throws descriptive error when pairing fails', async () => {
    const fetchMock = vi.fn(async () => new Response('unauthorized', { status: 401 }));
    vi.stubGlobal('fetch', fetchMock);
    await expect(
      pairWithCompanion({
        ...DEFAULT_SETTINGS,
        companionUrl: 'https://irc.example.com',
      }),
    ).rejects.toThrow('Companion pair failed (401)');
  });

  it('detectRecipientId resolves non-zero uid and ignores rejections or timeouts', async () => {
    expect(await detectRecipientId(async () => ({ uid: 12345 }))).toBe('12345');
    expect(await detectRecipientId(async () => ({ uid: 0 }))).toBe('');
    expect(await detectRecipientId(async () => { throw new Error('unsupported'); })).toBe('');
    expect(await detectRecipientId(() => new Promise(() => {}), 10)).toBe('');
  });
});
