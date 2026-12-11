import type { VoiceSendMode } from '../audio/voice';

export interface AppSettings {
  sojuWsUrl: string;
  username: string;
  password: string;
  nick: string;
  companionUrl: string;
  pinnedChannels: string[];
  micSource: 'glasses' | 'phone';
  voiceSendMode: VoiceSendMode;
  pairToken: string;
  recipientId?: string;
}

export const DEFAULT_SETTINGS: AppSettings = {
  sojuWsUrl: '',
  username: '',
  password: '',
  nick: '',
  companionUrl: '',
  pinnedChannels: [],
  micSource: 'glasses',
  voiceSendMode: 'confirm',
  pairToken: '',
  recipientId: '',
};

const SETTINGS_KEY = 'soju_evenhub_settings_v1';
const PAIR_FETCH_TIMEOUT_MS = 15_000;

export interface StorageBridge {
  setLocalStorage(key: string, value: string): Promise<boolean>;
  getLocalStorage(key: string): Promise<string>;
}

export async function loadSettings(bridge: StorageBridge): Promise<AppSettings> {
  try {
    const raw = await bridge.getLocalStorage(SETTINGS_KEY);
    if (!raw) return { ...DEFAULT_SETTINGS, pinnedChannels: [] };
    const parsed = JSON.parse(raw) as Partial<AppSettings>;
    return {
      ...DEFAULT_SETTINGS,
      ...parsed,
      pinnedChannels: Array.isArray(parsed.pinnedChannels) ? parsed.pinnedChannels : [],
      recipientId: typeof parsed.recipientId === 'string' ? parsed.recipientId : '',
    };
  } catch {
    return { ...DEFAULT_SETTINGS, pinnedChannels: [] };
  }
}

export async function saveSettings(bridge: StorageBridge, settings: AppSettings): Promise<void> {
  await bridge.setLocalStorage(SETTINGS_KEY, JSON.stringify(settings));
}

export async function pairWithCompanion(settings: AppSettings): Promise<string> {
  const base = settings.companionUrl.replace(/\/+$/, '');
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), PAIR_FETCH_TIMEOUT_MS);
  const headers: Record<string, string> = { 'Content-Type': 'application/json' };
  if (settings.pairToken) {
    headers.Authorization = `Bearer ${settings.pairToken}`;
  }
  try {
    const resp = await fetch(`${base}/api/pair`, {
      method: 'POST',
      headers,
      body: JSON.stringify({
        pairToken: settings.pairToken,
        recipientId: (settings.recipientId || '').trim(),
        sojuWsUrl: settings.sojuWsUrl,
        username: settings.username,
        password: settings.password,
        nick: settings.nick || settings.username,
        pinnedChannels: settings.pinnedChannels,
      }),
      signal: controller.signal,
    });
    if (!resp.ok) {
      throw new Error(`Companion pair failed (${resp.status})`);
    }
    const data = (await resp.json()) as { pairToken: string };
    return data.pairToken;
  } finally {
    clearTimeout(timer);
  }
}
