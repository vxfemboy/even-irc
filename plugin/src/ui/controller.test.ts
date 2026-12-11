import { describe, expect, it, vi } from 'vitest';
import { OsEventTypeList, validateEvenHubPageContainer } from '@evenrealities/even_hub_sdk';
import { SojuClient } from '../irc/client';
import { VoiceController } from '../audio/voice';
import { MIN_RECORDING_BYTES } from '../audio/wav';
import { GlassesUIController } from './controller';

function makeBridge() {
  return {
    createStartUpPageContainer: vi.fn().mockImplementation(async (c) => {
      const res = validateEvenHubPageContainer(c);
      if (!res.valid) throw new Error(res.message);
      return 0;
    }),
    rebuildPageContainer: vi.fn().mockImplementation(async (c) => {
      const res = validateEvenHubPageContainer(c);
      if (!res.valid) throw new Error(res.message);
      return true;
    }),
    textContainerUpgrade: vi.fn().mockResolvedValue(true),
    setLocalStorage: vi.fn().mockResolvedValue(true),
    getLocalStorage: vi.fn().mockResolvedValue(''),
  };
}

describe('GlassesUIController', () => {
  it('navigates from channel list to chat and back on double click', async () => {
    const bridge = makeBridge();
    const irc = new SojuClient();
    irc.store.ensureBuffer('#even');
    const voice = new VoiceController({
      audioControl: vi.fn().mockResolvedValue(true),
      transcribe: vi.fn().mockResolvedValue('hi'),
      onSend: vi.fn(),
      onState: vi.fn(),
      getMode: () => 'confirm',
    });

    const ui = new GlassesUIController(bridge as never, irc, voice, vi.fn());
    await ui.init();
    expect(ui.view).toBe('list');
    expect(bridge.createStartUpPageContainer).toHaveBeenCalledTimes(1);

    // Protobuf omits 0 values as undefined for currentSelectItemIndex and eventType
    await ui.handleEvent({ listEvent: {} } as never);
    expect(ui.view).toBe('chat');
    expect(bridge.setLocalStorage).toHaveBeenLastCalledWith(
      'soju_evenhub_bg_state',
      JSON.stringify({ view: 'chat', activeBuffer: '#even' }),
    );

    await ui.handleEvent({ sysEvent: { eventType: OsEventTypeList.DOUBLE_CLICK_EVENT } } as never);
    expect(ui.view).toBe('list');
    expect(bridge.setLocalStorage).toHaveBeenLastCalledWith(
      'soju_evenhub_bg_state',
      JSON.stringify({ view: 'list', activeBuffer: null }),
    );
  });

  it('restores saved chat buffer from localStorage and ignores corrupted JSON', async () => {
    const bridge = makeBridge();
    bridge.getLocalStorage.mockResolvedValueOnce(JSON.stringify({ view: 'chat', activeBuffer: '#ops' }));
    const irc = new SojuClient();
    const setActiveSpy = vi.spyOn(irc, 'setActiveTarget');
    const voice = new VoiceController({
      audioControl: vi.fn().mockResolvedValue(true),
      transcribe: vi.fn().mockResolvedValue('hi'),
      onSend: vi.fn(),
      onState: vi.fn(),
      getMode: () => 'confirm',
    });

    const ui = new GlassesUIController(bridge as never, irc, voice, vi.fn());
    await ui.init();
    expect(ui.view).toBe('chat');
    expect(setActiveSpy).toHaveBeenCalledWith('#ops');

    const badBridge = makeBridge();
    badBridge.getLocalStorage.mockResolvedValueOnce('{not-json');
    const ui2 = new GlassesUIController(badBridge as never, new SojuClient(), voice, vi.fn());
    await ui2.init();
    expect(ui2.view).toBe('list');
  });

  it('handles voice hold-to-speak confirm and cancel flows', async () => {
    const bridge = makeBridge();
    const irc = new SojuClient();
    irc.store.ensureBuffer('#even');
    const onSend = vi.fn();
    const voice = new VoiceController({
      audioControl: vi.fn().mockResolvedValue(true),
      transcribe: vi.fn().mockResolvedValue('deploying now'),
      onSend,
      onState: vi.fn(),
      getMode: () => 'confirm',
    });

    const ui = new GlassesUIController(bridge as never, irc, voice, vi.fn());
    await ui.init();
    await ui.handleEvent({ listEvent: { currentSelectItemIndex: 0, eventType: OsEventTypeList.CLICK_EVENT } } as never);

    await ui.handleEvent({ sysEvent: { eventType: OsEventTypeList.LONG_PRESS_EVENT } } as never);
    await ui.handleEvent({ audioEvent: { audioPcm: new Uint8Array(MIN_RECORDING_BYTES) } } as never);
    await ui.handleEvent({ sysEvent: { eventType: OsEventTypeList.LONG_PRESS_RELEASE_EVENT } } as never);
    expect(ui.view).toBe('confirm');

    // Confirm on single click (including protobuf omitted eventType = undefined)
    await ui.handleEvent({ sysEvent: {} } as never);
    expect(onSend).toHaveBeenCalledWith('#even', 'deploying now');
    expect(ui.view).toBe('chat');

    // Second recording cancelled on double click
    await ui.handleEvent({ sysEvent: { eventType: OsEventTypeList.LONG_PRESS_EVENT } } as never);
    await ui.handleEvent({ audioEvent: { audioPcm: new Uint8Array(MIN_RECORDING_BYTES) } } as never);
    await ui.handleEvent({ sysEvent: { eventType: OsEventTypeList.LONG_PRESS_RELEASE_EVENT } } as never);
    expect(ui.view).toBe('confirm');

    await ui.handleEvent({ sysEvent: { eventType: OsEventTypeList.DOUBLE_CLICK_EVENT } } as never);
    expect(onSend).toHaveBeenCalledTimes(1);
    expect(ui.view).toBe('chat');
  });

  it('handles scroll-top history, contextual menu actions, and foreground lifecycle events', async () => {
    const bridge = makeBridge();
    const irc = new SojuClient();
    irc.store.addMessage(
      '#even',
      { id: 'm1', sender: 'alice', text: 'older', time: '2026-01-01T00:00:00Z' },
      'me',
      null,
    );
    const reqLatestSpy = vi.spyOn(irc, 'requestLatestHistory');
    const reqOlderSpy = vi.spyOn(irc, 'requestOlderHistory');
    const markReadSpy = vi.spyOn(irc, 'markRead');
    const onToggleMic = vi.fn();
    const voice = new VoiceController({
      audioControl: vi.fn().mockResolvedValue(true),
      transcribe: vi.fn().mockResolvedValue('hi'),
      onSend: vi.fn(),
      onState: vi.fn(),
      getMode: () => 'confirm',
    });

    const ui = new GlassesUIController(bridge as never, irc, voice, onToggleMic);
    await ui.init();
    await ui.handleEvent({ listEvent: { currentSelectItemIndex: 0, eventType: OsEventTypeList.CLICK_EVENT } } as never);

    await ui.handleEvent({ textEvent: { eventType: OsEventTypeList.SCROLL_TOP_EVENT } } as never);
    expect(reqOlderSpy).toHaveBeenCalledWith('#even', '2026-01-01T00:00:00Z');

    await ui.handleEvent({ menuItemClickEvent: { itemID: 1 } } as never);
    expect(reqLatestSpy).toHaveBeenCalledWith('#even');

    await ui.handleEvent({ menuItemClickEvent: { itemID: 2 } } as never);
    expect(markReadSpy).toHaveBeenCalledWith('#even');

    await ui.handleEvent({ menuItemClickEvent: { itemID: 3 } } as never);
    expect(onToggleMic).toHaveBeenCalledTimes(1);

    await ui.handleEvent({ sysEvent: { eventType: OsEventTypeList.FOREGROUND_EXIT_EVENT } } as never);
    expect(bridge.setLocalStorage).toHaveBeenCalled();

    const rebuildsBefore = bridge.rebuildPageContainer.mock.calls.length;
    await ui.handleEvent({ sysEvent: { eventType: OsEventTypeList.FOREGROUND_ENTER_EVENT } } as never);
    expect(bridge.rebuildPageContainer.mock.calls.length).toBe(rebuildsBefore + 1);
  });

  it('enforces list item count <= 20, label length <= 64, and uses textContainerUpgrade for chat updates', async () => {
    const bridge = makeBridge();
    const irc = new SojuClient();
    for (let i = 0; i < 25; i++) {
      irc.store.ensureBuffer(`#${String(i).padStart(2, '0')}-${'x'.repeat(70)}`);
    }
    const voice = new VoiceController({
      audioControl: vi.fn().mockResolvedValue(true),
      transcribe: vi.fn().mockResolvedValue('hi'),
      onSend: vi.fn(),
      onState: vi.fn(),
      getMode: () => 'confirm',
    });

    const ui = new GlassesUIController(bridge as never, irc, voice, vi.fn());
    await ui.init();
    const startupPayload = bridge.createStartUpPageContainer.mock.calls[0][0];
    const items = startupPayload.listObject[0].itemContainer.itemName;
    expect(items.length).toBe(20);
    for (const label of items) {
      expect(label.length).toBeLessThanOrEqual(64);
    }

    await ui.handleEvent({ listEvent: { currentSelectItemIndex: 0, eventType: OsEventTypeList.CLICK_EVENT } } as never);
    const rebuildsAfterEnter = bridge.rebuildPageContainer.mock.calls.length;

    irc.store.addMessage(
      irc.store.getSortedBuffers()[0].name,
      { id: 'm2', sender: 'bob', text: 'hello', time: '2026-01-01T00:01:00Z' },
      'me',
      null,
    );
    await ui.render();

    expect(bridge.textContainerUpgrade).toHaveBeenCalled();
    expect(bridge.rebuildPageContainer).toHaveBeenCalledTimes(rebuildsAfterEnter);
  });

  it('falls back to rebuildPageContainer when textContainerUpgrade returns false and serializes concurrent renders', async () => {
    let activeBridgeCalls = 0;
    let maxConcurrentBridgeCalls = 0;
    const bridge = makeBridge();
    bridge.createStartUpPageContainer.mockImplementation(async (c) => {
      activeBridgeCalls++;
      maxConcurrentBridgeCalls = Math.max(maxConcurrentBridgeCalls, activeBridgeCalls);
      await Promise.resolve();
      const res = validateEvenHubPageContainer(c);
      activeBridgeCalls--;
      if (!res.valid) throw new Error(res.message);
      return 0;
    });
    bridge.rebuildPageContainer.mockImplementation(async (c) => {
      activeBridgeCalls++;
      maxConcurrentBridgeCalls = Math.max(maxConcurrentBridgeCalls, activeBridgeCalls);
      await Promise.resolve();
      const res = validateEvenHubPageContainer(c);
      activeBridgeCalls--;
      if (!res.valid) throw new Error(res.message);
      return true;
    });
    bridge.textContainerUpgrade.mockResolvedValueOnce(false);

    const irc = new SojuClient();
    irc.store.ensureBuffer('#even');
    const voice = new VoiceController({
      audioControl: vi.fn().mockResolvedValue(true),
      transcribe: vi.fn().mockResolvedValue('hi'),
      onSend: vi.fn(),
      onState: vi.fn(),
      getMode: () => 'confirm',
    });

    const ui = new GlassesUIController(bridge as never, irc, voice, vi.fn());
    await Promise.all([ui.init(), ui.render()]);
    expect(bridge.createStartUpPageContainer).toHaveBeenCalledTimes(1);

    await ui.handleEvent({ listEvent: { currentSelectItemIndex: 0, eventType: OsEventTypeList.CLICK_EVENT } } as never);
    const rebuildsBefore = bridge.rebuildPageContainer.mock.calls.length;

    irc.store.addMessage('#even', { id: 'm1', sender: 'alice', text: 'first', time: '2026-01-01T00:00:00Z' }, 'me', null);
    const p1 = ui.render();
    irc.store.addMessage('#even', { id: 'm2', sender: 'bob', text: 'second', time: '2026-01-01T00:01:00Z' }, 'me', null);
    const p2 = ui.render();
    await Promise.all([p1, p2]);

    expect(bridge.textContainerUpgrade).toHaveBeenCalled();
    expect(bridge.rebuildPageContainer.mock.calls.length).toBeGreaterThan(rebuildsBefore);
    expect(maxConcurrentBridgeCalls).toBe(1);
  });

  it('checks createStartUpPageContainer and rebuildPageContainer return codes before marking rendered state', async () => {
    const bridge = makeBridge();
    bridge.createStartUpPageContainer.mockResolvedValueOnce(1); // non-zero failure
    const irc = new SojuClient();
    irc.store.ensureBuffer('#even');
    const voice = new VoiceController({
      audioControl: vi.fn().mockResolvedValue(true),
      transcribe: vi.fn().mockResolvedValue('hi'),
      onSend: vi.fn(),
      onState: vi.fn(),
      getMode: () => 'confirm',
    });

    const ui = new GlassesUIController(bridge as never, irc, voice, vi.fn());
    await ui.init();
    expect(bridge.createStartUpPageContainer).toHaveBeenCalledTimes(1);
    expect(bridge.rebuildPageContainer).toHaveBeenCalledTimes(0);

    // Next render retries createStartUpPageContainer because initialized remained false
    await ui.render();
    expect(bridge.createStartUpPageContainer).toHaveBeenCalledTimes(2);

    // Now test rebuildPageContainer failure preserves ability to retry same signature
    bridge.rebuildPageContainer.mockResolvedValueOnce(false);
    await ui.handleEvent({ listEvent: { currentSelectItemIndex: 0, eventType: OsEventTypeList.CLICK_EVENT } } as never);
    expect(bridge.rebuildPageContainer).toHaveBeenCalledTimes(1);

    await ui.render();
    expect(bridge.rebuildPageContainer).toHaveBeenCalledTimes(2);
  });

  it('serializes runBridgeOp with renders and cancels active voice on exit events and mic toggle', async () => {
    let activeBridgeCalls = 0;
    let maxConcurrent = 0;
    const bridge = makeBridge();
    bridge.textContainerUpgrade.mockImplementation(async () => {
      activeBridgeCalls++;
      maxConcurrent = Math.max(maxConcurrent, activeBridgeCalls);
      await Promise.resolve();
      activeBridgeCalls--;
      return true;
    });
    const audioControl = vi.fn().mockImplementation(async () => {
      activeBridgeCalls++;
      maxConcurrent = Math.max(maxConcurrent, activeBridgeCalls);
      await Promise.resolve();
      activeBridgeCalls--;
      return true;
    });

    const irc = new SojuClient();
    irc.store.ensureBuffer('#even');
    let uiRef: GlassesUIController | null = null;
    const voice = new VoiceController({
      audioControl: (isOpen) => uiRef!.runBridgeOp(() => audioControl(isOpen)),
      transcribe: vi.fn().mockResolvedValue('hi'),
      onSend: vi.fn(),
      onState: vi.fn(),
      getMode: () => 'confirm',
    });
    const onToggleMic = vi.fn();
    uiRef = new GlassesUIController(bridge as never, irc, voice, onToggleMic);
    await uiRef.init();
    await uiRef.handleEvent({ listEvent: { currentSelectItemIndex: 0, eventType: OsEventTypeList.CLICK_EVENT } } as never);

    // Interleave textContainerUpgrade and runBridgeOp(audioControl)
    irc.store.addMessage('#even', { id: 'm1', sender: 'bob', text: 'hi', time: '2026-01-01T00:00:00Z' }, 'me', null);
    await Promise.all([
      uiRef.render(),
      uiRef.handleEvent({ sysEvent: { eventType: OsEventTypeList.LONG_PRESS_EVENT } } as never),
    ]);
    expect(maxConcurrent).toBe(1);
    expect(voice.state.kind).toBe('recording');

    // MENU_TOGGLE_MIC cancels active recording before toggling
    await uiRef.handleEvent({ menuItemClickEvent: { itemID: 3 } } as never);
    expect(voice.state.kind).toBe('idle');
    expect(onToggleMic).toHaveBeenCalledTimes(1);
    expect(audioControl).toHaveBeenLastCalledWith(false);

    // Exit events (FOREGROUND_EXIT_EVENT, ABNORMAL_EXIT_EVENT, SYSTEM_EXIT_EVENT) cancel active recording
    for (const exitEvt of [
      OsEventTypeList.FOREGROUND_EXIT_EVENT,
      OsEventTypeList.ABNORMAL_EXIT_EVENT,
      OsEventTypeList.SYSTEM_EXIT_EVENT,
    ]) {
      await uiRef.handleEvent({ sysEvent: { eventType: OsEventTypeList.LONG_PRESS_EVENT } } as never);
      expect(voice.state.kind).toBe('recording');
      await uiRef.handleEvent({ sysEvent: { eventType: exitEvt } } as never);
      expect(voice.state.kind).toBe('idle');
      expect(audioControl).toHaveBeenLastCalledWith(false);
    }
  });

  it('surfaces irc.lastError in glasses header', async () => {
    const bridge = makeBridge();
    const irc = new SojuClient(() => {
      throw new Error('no ws');
    });
    irc.connect({ wsUrl: 'wss://x/ws', username: 'bad user', password: 'pw', nick: 'bad user' });
    const voice = new VoiceController({
      audioControl: vi.fn().mockResolvedValue(true),
      transcribe: vi.fn(),
      onSend: vi.fn(),
      onState: vi.fn(),
      getMode: () => 'confirm',
    });

    const ui = new GlassesUIController(bridge as never, irc, voice, vi.fn());
    await ui.init();
    const payload = bridge.createStartUpPageContainer.mock.calls[0][0];
    expect(payload.textObject[0].content).toContain('error:');
  });
});
