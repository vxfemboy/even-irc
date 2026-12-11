import { describe, expect, it, vi } from 'vitest';
import { DEFAULT_SETTINGS, loadSettings, pairWithCompanion, saveSettings } from './settings';

describe('settings persistence', () => {
  it('saves and loads settings through bridge localStorage', async () => {
    const map = new Map<string, string>();
    const bridge = {
      setLocalStorage: vi.fn(async (k: string, v: string) => {
        map.set(k, v);
        return true;
      }),
      getLocalStorage: vi.fn(async (k: string) => map.get(k) ?? ''),
    };
    const next = { ...DEFAULT_SETTINGS, username: 'alice', voiceSendMode: 'instant' as const };
    await saveSettings(bridge, next);
    const loaded = await loadSettings(bridge);
    expect(loaded.username).toBe('alice');
    expect(loaded.voiceSendMode).toBe('instant');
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

  it('pairs with companion and returns pairToken', async () => {
    const fetchMock = vi.fn(async () =>
      new Response(JSON.stringify({ pairToken: 'tok-123' }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    vi.stubGlobal('fetch', fetchMock);
    try {
      const token = await pairWithCompanion({
        ...DEFAULT_SETTINGS,
        companionUrl: 'https://irc.example.com/',
        sojuWsUrl: 'wss://irc.example.com/ws',
        username: 'alice',
        password: 'secret',
        pinnedChannels: ['#even'],
      });
      expect(token).toBe('tok-123');
      expect(fetchMock).toHaveBeenCalledWith(
        'https://irc.example.com/api/pair',
        expect.objectContaining({ method: 'POST' }),
      );
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('throws descriptive error when pairing fails', async () => {
    const fetchMock = vi.fn(async () => new Response('unauthorized', { status: 401 }));
    vi.stubGlobal('fetch', fetchMock);
    try {
      await expect(
        pairWithCompanion({
          ...DEFAULT_SETTINGS,
          companionUrl: 'https://irc.example.com',
        }),
      ).rejects.toThrow('Companion pair failed (401)');
    } finally {
      vi.unstubAllGlobals();
    }
  });
});
