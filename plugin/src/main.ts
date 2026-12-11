import { AudioInputSource, waitForEvenAppBridge } from '@evenrealities/even_hub_sdk';
import { uploadPcmToSTT } from './audio/wav';
import { VoiceController } from './audio/voice';
import { SojuClient } from './irc/client';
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

async function bootstrap(): Promise<void> {
  const bridge = await waitForEvenAppBridge();
  let settings = await loadSettings(bridge);
  const irc = new SojuClient();

  let ui: GlassesUIController | null = null;
  const voice = new VoiceController({
    audioControl: (isOpen) =>
      bridge.audioControl(
        isOpen,
        settings.micSource === 'phone' ? AudioInputSource.Phone : AudioInputSource.Glasses,
      ),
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
    void ui?.render();
  });

  bridge.onEvenHubEvent((event) => {
    void ui?.handleEvent(event);
  });

  await ui.init();

  const applyAndConnect = async (next: AppSettings) => {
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
        nick: settings.nick || settings.username,
      });
    }
  };

  const setStatus = bindSettingsForm(() => settings, applyAndConnect);
  if (settings.sojuWsUrl && settings.username) {
    for (const ch of settings.pinnedChannels) irc.store.ensureBuffer(ch);
    irc.connect({
      wsUrl: settings.sojuWsUrl,
      username: settings.username,
      password: settings.password,
      nick: settings.nick || settings.username,
    });
    setStatus('Connecting...');
  }
}

void bootstrap();
