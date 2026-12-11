import { AudioInputSource, waitForEvenAppBridge } from '@evenrealities/even_hub_sdk';
import { uploadPcmToSTT } from './audio/wav';
import { VoiceController } from './audio/voice';
import { isValidIrcToken, SojuClient } from './irc/client';
import { AppSettings, loadSettings, pairWithCompanion, saveSettings } from './settings/settings';
import { GlassesUIController } from './ui/controller';

function bindSettingsForm(
  getCurrent: () => AppSettings,
  onSave: (next: AppSettings) => Promise<void>,
): (msg: string) => void {
  const getInput = (id: string) => document.getElementById(id) as HTMLInputElement | HTMLSelectElement | null;
  const setStatus = (msg: string) => {
    const el = document.getElementById('status');
    if (el) el.textContent = msg;
  };

  const initial = getCurrent();
  const setField = (id: string, value: string) => {
    const el = getInput(id);
    if (el) el.value = value;
  };
  setField('sojuWsUrl', initial.sojuWsUrl);
  setField('username', initial.username);
  setField('password', initial.password);
  setField('nick', initial.nick);
  setField('companionUrl', initial.companionUrl);
  setField('recipientId', initial.recipientId || '');
  setField('pinnedChannels', initial.pinnedChannels.join(', '));
  setField('micSource', initial.micSource);
  setField('voiceSendMode', initial.voiceSendMode);

  const form = document.getElementById('settings-form');
  form?.addEventListener('submit', async (e) => {
    e.preventDefault();
    const pinned = (getInput('pinnedChannels')?.value || '')
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);
    const next: AppSettings = {
      ...getCurrent(),
      sojuWsUrl: getInput('sojuWsUrl')?.value.trim() || '',
      username: getInput('username')?.value.trim() || '',
      password: getInput('password')?.value || '',
      nick: getInput('nick')?.value.trim() || '',
      companionUrl: getInput('companionUrl')?.value.trim() || '',
      recipientId: getInput('recipientId')?.value.trim() || '',
      pinnedChannels: pinned,
      micSource: (getInput('micSource')?.value as 'glasses' | 'phone') || 'glasses',
      voiceSendMode: (getInput('voiceSendMode')?.value as 'confirm' | 'instant') || 'confirm',
    };
    setStatus('Pairing & connecting...');
    try {
      await onSave(next);
      setStatus('Connected & paired');
    } catch (err) {
      setStatus(`Error: ${err instanceof Error ? err.message : String(err)}`);
    }
  });
  return setStatus;
}

export async function detectRecipientId(
  getUserInfo: () => Promise<{ uid?: number }>,
  timeoutMs = 2000,
): Promise<string> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    const info = await Promise.race([
      getUserInfo(),
      new Promise<null>((resolve) => {
        timer = setTimeout(() => resolve(null), timeoutMs);
      }),
    ]);
    if (info && info.uid) {
      return String(info.uid);
    }
  } catch {
    // getUserInfo may be unsupported in dev/simulator hosts
  } finally {
    if (timer !== undefined) clearTimeout(timer);
  }
  return '';
}

async function bootstrap(): Promise<void> {
  const bridge = await waitForEvenAppBridge();
  let settings = await loadSettings(bridge);
  if (!settings.recipientId) {
    const detected = await detectRecipientId(() => bridge.getUserInfo());
    if (detected) {
      settings = { ...settings, recipientId: detected };
    }
  }

  const irc = new SojuClient();
  let ui: GlassesUIController | null = null;
  let setStatus: (msg: string) => void = () => {};

  const voice = new VoiceController({
    audioControl: (isOpen) => {
      const exec = () =>
        bridge.audioControl(
          isOpen,
          settings.micSource === 'phone' ? AudioInputSource.Phone : AudioInputSource.Glasses,
        );
      return ui ? ui.runBridgeOp(exec) : exec();
    },
    transcribe: (pcm) => uploadPcmToSTT(settings.companionUrl, settings.pairToken, pcm),
    onSend: (target, text) => irc.sendPrivmsg(target, text),
    onState: () => {
      void ui?.render();
    },
    getMode: () => settings.voiceSendMode,
  });

  ui = new GlassesUIController(bridge, irc, voice, () => {
    settings = { ...settings, micSource: settings.micSource === 'glasses' ? 'phone' : 'glasses' };
    const micEl = document.getElementById('micSource') as HTMLSelectElement | null;
    if (micEl) micEl.value = settings.micSource;
    void saveSettings(bridge, settings);
  });

  irc.onStateChange(() => {
    if (irc.lastError) {
      setStatus(`Error: ${irc.lastError}`);
    }
    void ui?.render();
  });

  bridge.onEvenHubEvent((event) => {
    void ui?.handleEvent(event);
  });

  window.addEventListener('beforeunload', () => {
    void voice.cancelActive();
    irc.disconnect();
  });

  await ui.init();

  const applyAndConnect = async (next: AppSettings) => {
    if (!isValidIrcToken(next.username)) {
      throw new Error('IRC username must not contain spaces or control characters');
    }
    const effectiveNick = next.nick || next.username;
    if (!isValidIrcToken(effectiveNick)) {
      throw new Error('IRC nick must not contain spaces or control characters');
    }
    for (const ch of next.pinnedChannels) {
      if (!isValidIrcToken(ch)) {
        throw new Error(`Invalid pinned channel: ${ch}`);
      }
    }
    if (next.micSource !== settings.micSource) {
      await voice.cancelActive();
    }
    const candidate = { ...next };
    if (candidate.companionUrl) {
      candidate.pairToken = await pairWithCompanion(candidate);
    }
    settings = candidate;
    await saveSettings(bridge, settings);
    for (const ch of settings.pinnedChannels) {
      irc.store.ensureBuffer(ch);
    }
    if (settings.sojuWsUrl && settings.username) {
      irc.connect({
        wsUrl: settings.sojuWsUrl,
        username: settings.username,
        password: settings.password,
        nick: effectiveNick,
      });
    }
  };

  setStatus = bindSettingsForm(() => settings, applyAndConnect);
  if (settings.sojuWsUrl && settings.username) {
    for (const ch of settings.pinnedChannels) irc.store.ensureBuffer(ch);
    irc.connect({
      wsUrl: settings.sojuWsUrl,
      username: settings.username,
      password: settings.password,
      nick: settings.nick || settings.username,
    });
    setStatus(irc.lastError ? `Error: ${irc.lastError}` : 'Connecting...');
  }
}

if (typeof window !== 'undefined' && typeof document !== 'undefined') {
  void bootstrap().catch((err) => {
    const el = document.getElementById('status');
    if (el) el.textContent = `Init error: ${err instanceof Error ? err.message : String(err)}`;
  });
}
