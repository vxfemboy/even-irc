import {
  CreateStartUpPageContainer,
  ListContainerProperty,
  ListItemContainerProperty,
  MenuContainerProperty,
  MenuItemProperty,
  OsEventTypeList,
  RebuildPageContainer,
  StartUpPageCreateResult,
  TextContainerProperty,
  TextContainerUpgrade,
  type EvenAppBridge,
  type EvenHubEvent,
} from '@evenrealities/even_hub_sdk';
import type { SojuClient } from '../irc/client';
import type { VoiceController } from '../audio/voice';
import { formatBufferLabel, formatChatTranscript } from './format';

const MENU_REFRESH = 1;
const MENU_MARK_READ = 2;
const MENU_TOGGLE_MIC = 3;
const BG_STATE_KEY = 'soju_evenhub_bg_state';

const MAX_LIST_ITEMS = 20;
const MAX_LIST_ITEM_CHARS = 64;
const MAX_PAGE_TEXT_CHARS = 1000;
const MAX_UPGRADE_TEXT_CHARS = 1800;

export class GlassesUIController {
  private _view: 'list' | 'chat' | 'confirm' = 'list';
  private activeBuffer: string | null = null;
  private initialized = false;
  private renderedView: 'list' | 'chat' | 'confirm' | null = null;
  private lastHeaderContent = '';
  private lastChatContent = '';
  private lastRenderSignature = '';

  private renderInFlight: Promise<void> | null = null;
  private renderQueued = false;
  private forceRebuildQueued = false;
  private waiters: Array<{ resolve: () => void; reject: (err: unknown) => void }> = [];
  private bridgeChain: Promise<void> = Promise.resolve();

  constructor(
    private bridge: Pick<
      EvenAppBridge,
      'createStartUpPageContainer' | 'rebuildPageContainer' | 'textContainerUpgrade' | 'setLocalStorage' | 'getLocalStorage'
    >,
    private irc: SojuClient,
    private voice: VoiceController,
    private onToggleMic: () => void,
  ) {}

  get view(): 'list' | 'chat' | 'confirm' {
    return this._view;
  }

  private buildMenu(): MenuContainerProperty {
    return new MenuContainerProperty({
      menuItems: [
        new MenuItemProperty({ itemID: MENU_REFRESH, itemName: 'Refresh Channels' }),
        new MenuItemProperty({ itemID: MENU_MARK_READ, itemName: 'Mark Read' }),
        new MenuItemProperty({ itemID: MENU_TOGGLE_MIC, itemName: 'Toggle Mic' }),
      ],
    });
  }

  private enqueueBridge<T>(op: () => Promise<T>): Promise<T> {
    const next = this.bridgeChain.then(op, op);
    this.bridgeChain = next.then(
      () => undefined,
      () => undefined,
    );
    return next;
  }

  runBridgeOp<T>(op: () => Promise<T>): Promise<T> {
    return this.enqueueBridge(op);
  }

  async init(): Promise<void> {
    try {
      const saved = await this.enqueueBridge(() => this.bridge.getLocalStorage(BG_STATE_KEY));
      if (saved) {
        const parsed = JSON.parse(saved) as { view?: 'list' | 'chat'; activeBuffer?: string | null };
        if (parsed.view === 'chat' && parsed.activeBuffer) {
          this._view = 'chat';
          this.activeBuffer = parsed.activeBuffer;
          this.irc.setActiveTarget(parsed.activeBuffer);
        }
      }
    } catch {
      // ignore corrupted state
    }
    await this.renderInternal(true);
  }

  private async persistState(): Promise<void> {
    try {
      const serialized = JSON.stringify({
        view: this._view === 'confirm' ? 'chat' : this._view,
        activeBuffer: this.activeBuffer,
      });
      await this.enqueueBridge(() => this.bridge.setLocalStorage(BG_STATE_KEY, serialized));
    } catch {
      // ignore
    }
  }

  render(): Promise<void> {
    return this.renderInternal(false);
  }

  private renderInternal(forceRebuild: boolean): Promise<void> {
    if (forceRebuild) this.forceRebuildQueued = true;
    if (this.renderInFlight) {
      this.renderQueued = true;
      return new Promise<void>((resolve, reject) => {
        this.waiters.push({ resolve, reject });
      });
    }
    this.renderInFlight = this.runRenderLoop();
    return this.renderInFlight;
  }

  private async runRenderLoop(): Promise<void> {
    let err: unknown;
    let hasErr = false;
    try {
      do {
        const force = this.forceRebuildQueued;
        this.renderQueued = false;
        this.forceRebuildQueued = false;
        await this.performRender(force);
      } while (this.renderQueued);
    } catch (e) {
      err = e;
      hasErr = true;
      throw e;
    } finally {
      this.renderInFlight = null;
      const waiters = this.waiters;
      this.waiters = [];
      for (const w of waiters) {
        if (hasErr) w.reject(err);
        else w.resolve();
      }
    }
  }

  private async performRender(forceRebuild: boolean): Promise<void> {
    const vState = this.voice.state;
    if (vState.kind === 'confirming') {
      this._view = 'confirm';
    } else if (this._view === 'confirm') {
      this._view = 'chat';
    }

    const menuObject = this.buildMenu();

    const ircStatus = this.irc.lastError ? `error: ${this.irc.lastError}` : this.irc.status;

    if (this._view === 'list') {
      const buffers = this.irc.store.getSortedBuffers().slice(0, MAX_LIST_ITEMS);
      const labels =
        buffers.length > 0
          ? buffers.map((b) => formatBufferLabel(b).slice(0, MAX_LIST_ITEM_CHARS))
          : ['(No channels — check phone settings)'];
      const headerContent = `IRC · ${ircStatus}`.slice(0, MAX_PAGE_TEXT_CHARS);
      const signature = JSON.stringify({ view: 'list', headerContent, labels });
      if (this.initialized && !forceRebuild && signature === this.lastRenderSignature) return;

      const header = new TextContainerProperty({
        containerID: 1,
        containerName: 'header',
        xPosition: 16,
        yPosition: 8,
        width: 544,
        height: 36,
        content: headerContent,
      });
      const list = new ListContainerProperty({
        containerID: 2,
        containerName: 'channels',
        xPosition: 16,
        yPosition: 52,
        width: 544,
        height: 228,
        isEventCapture: 1,
        itemContainer: new ListItemContainerProperty({
          itemCount: labels.length,
          itemName: labels,
        }),
      });
      const data = { containerTotalNum: 2, textObject: [header], listObject: [list], menuObject };
      if (await this.commitFullPage(data)) {
        this.renderedView = 'list';
        this.lastHeaderContent = headerContent;
        this.lastChatContent = '';
        this.lastRenderSignature = signature;
      }
      return;
    }

    if (this._view === 'confirm' && vState.kind === 'confirming') {
      const headerContent = `Send to ${vState.target}? (Tap=Send, 2x=Cancel)`.slice(0, MAX_PAGE_TEXT_CHARS);
      const bodyContent = vState.transcript.slice(0, MAX_PAGE_TEXT_CHARS);
      const signature = JSON.stringify({ view: 'confirm', headerContent, bodyContent });
      if (this.initialized && !forceRebuild && signature === this.lastRenderSignature) return;

      const header = new TextContainerProperty({
        containerID: 1,
        containerName: 'header',
        xPosition: 16,
        yPosition: 8,
        width: 544,
        height: 36,
        content: headerContent,
      });
      const body = new TextContainerProperty({
        containerID: 2,
        containerName: 'confirm',
        xPosition: 16,
        yPosition: 52,
        width: 544,
        height: 228,
        isEventCapture: 1,
        content: bodyContent,
      });
      const data = { containerTotalNum: 2, textObject: [header, body], menuObject };
      if (await this.commitFullPage(data)) {
        this.renderedView = 'confirm';
        this.lastHeaderContent = headerContent;
        this.lastChatContent = bodyContent;
        this.lastRenderSignature = signature;
      }
      return;
    }

    const target = this.activeBuffer || '(none)';
    const buf = this.activeBuffer ? this.irc.store.getBuffer(this.activeBuffer) : undefined;
    let statusTag: string = ircStatus;
    if (vState.kind === 'recording') statusTag = 'REC • Listening...';
    else if (vState.kind === 'transcribing') statusTag = 'Transcribing...';
    else if (vState.kind === 'notice') statusTag = vState.message;

    const headerContent = `${target} · ${statusTag}`.slice(0, MAX_PAGE_TEXT_CHARS);
    const canUpgradeInPlace = this.initialized && this.renderedView === 'chat' && !forceRebuild;
    const messages = buf?.messages || [];

    if (canUpgradeInPlace) {
      const chatContent = formatChatTranscript(messages, MAX_UPGRADE_TEXT_CHARS);
      const signature = JSON.stringify({ view: 'chat', headerContent, chatContent });
      if (signature === this.lastRenderSignature) return;

      let upgraded = true;
      try {
        upgraded = await this.enqueueBridge(async () => {
          let ok = true;
          if (headerContent !== this.lastHeaderContent) {
            ok = await this.bridge.textContainerUpgrade(
              new TextContainerUpgrade({
                containerID: 1,
                containerName: 'header',
                contentOffset: 0,
                contentLength: 0,
                content: headerContent,
              }),
            );
          }
          if (ok && chatContent !== this.lastChatContent) {
            ok = await this.bridge.textContainerUpgrade(
              new TextContainerUpgrade({
                containerID: 2,
                containerName: 'chat',
                contentOffset: 0,
                contentLength: 0,
                content: chatContent,
              }),
            );
          }
          return ok;
        });
      } catch {
        upgraded = false;
      }

      if (upgraded) {
        this.lastHeaderContent = headerContent;
        this.lastChatContent = chatContent;
        this.lastRenderSignature = signature;
        return;
      }
    }

    const chatContent = formatChatTranscript(messages, MAX_PAGE_TEXT_CHARS);
    const signature = JSON.stringify({ view: 'chat', headerContent, chatContent });
    if (this.initialized && !forceRebuild && signature === this.lastRenderSignature) return;

    const header = new TextContainerProperty({
      containerID: 1,
      containerName: 'header',
      xPosition: 16,
      yPosition: 8,
      width: 544,
      height: 36,
      content: headerContent,
    });
    const chat = new TextContainerProperty({
      containerID: 2,
      containerName: 'chat',
      xPosition: 16,
      yPosition: 52,
      width: 544,
      height: 228,
      isEventCapture: 1,
      content: chatContent,
    });
    const data = { containerTotalNum: 2, textObject: [header, chat], menuObject };
    if (await this.commitFullPage(data)) {
      this.renderedView = 'chat';
      this.lastHeaderContent = headerContent;
      this.lastChatContent = chatContent;
      this.lastRenderSignature = signature;
    }
  }

  private async commitFullPage(data: {
    containerTotalNum: number;
    textObject: TextContainerProperty[];
    listObject?: ListContainerProperty[];
    menuObject: MenuContainerProperty;
  }): Promise<boolean> {
    return this.enqueueBridge(async () => {
      if (!this.initialized) {
        const res = await this.bridge.createStartUpPageContainer(new CreateStartUpPageContainer(data));
        const ok = StartUpPageCreateResult.normalize(res) === StartUpPageCreateResult.success;
        if (ok) {
          this.initialized = true;
        }
        return ok;
      }
      return (await this.bridge.rebuildPageContainer(new RebuildPageContainer(data))) === true;
    });
  }

  async handleEvent(event: EvenHubEvent): Promise<void> {
    if (event.audioEvent?.audioPcm) {
      this.voice.pushPcm(event.audioEvent.audioPcm);
      return;
    }

    if (event.menuItemClickEvent) {
      switch (event.menuItemClickEvent.itemID) {
        case MENU_REFRESH:
          if (this.activeBuffer) this.irc.requestLatestHistory(this.activeBuffer);
          await this.render();
          return;
        case MENU_MARK_READ:
          if (this.activeBuffer) this.irc.markRead(this.activeBuffer);
          await this.render();
          return;
        case MENU_TOGGLE_MIC:
          await this.voice.cancelActive();
          this.onToggleMic();
          await this.render();
          return;
      }
    }

    if (event.listEvent && this._view === 'list') {
      const type = event.listEvent.eventType ?? OsEventTypeList.CLICK_EVENT;
      if (type === OsEventTypeList.CLICK_EVENT) {
        const idx = event.listEvent.currentSelectItemIndex ?? 0;
        const buffers = this.irc.store.getSortedBuffers().slice(0, MAX_LIST_ITEMS);
        if (buffers[idx]) {
          this.activeBuffer = buffers[idx].name;
          this._view = 'chat';
          this.irc.setActiveTarget(this.activeBuffer);
          this.irc.requestLatestHistory(this.activeBuffer);
          await this.persistState();
          await this.render();
        }
      }
      return;
    }

    if (event.textEvent && this._view === 'chat') {
      if (event.textEvent.eventType === OsEventTypeList.SCROLL_TOP_EVENT && this.activeBuffer) {
        const buf = this.irc.store.getBuffer(this.activeBuffer);
        const oldest = buf?.messages[0]?.time;
        if (oldest) this.irc.requestOlderHistory(this.activeBuffer, oldest);
      }
      return;
    }

    const sys = event.sysEvent;
    if (!sys) return;
    const type = sys.eventType ?? OsEventTypeList.CLICK_EVENT;

    if (
      type === OsEventTypeList.FOREGROUND_EXIT_EVENT ||
      type === OsEventTypeList.ABNORMAL_EXIT_EVENT ||
      type === OsEventTypeList.SYSTEM_EXIT_EVENT
    ) {
      await this.voice.cancelActive();
      await this.persistState();
      return;
    }
    if (type === OsEventTypeList.FOREGROUND_ENTER_EVENT) {
      if (this.activeBuffer) this.irc.requestLatestHistory(this.activeBuffer);
      await this.renderInternal(true);
      return;
    }

    if (this._view === 'confirm' || this.voice.state.kind === 'confirming') {
      if (type === OsEventTypeList.CLICK_EVENT) {
        this.voice.confirmSend();
        this._view = 'chat';
        await this.render();
      } else if (type === OsEventTypeList.DOUBLE_CLICK_EVENT) {
        this.voice.cancelConfirm();
        this._view = 'chat';
        await this.render();
      }
      return;
    }

    if (this._view === 'chat') {
      if (type === OsEventTypeList.DOUBLE_CLICK_EVENT) {
        await this.voice.cancelActive();
        this._view = 'list';
        this.activeBuffer = null;
        this.irc.setActiveTarget(null);
        await this.persistState();
        await this.render();
      } else if (type === OsEventTypeList.LONG_PRESS_EVENT && this.activeBuffer) {
        await this.voice.startRecording(this.activeBuffer);
        await this.render();
      } else if (type === OsEventTypeList.LONG_PRESS_RELEASE_EVENT) {
        await this.voice.stopAndTranscribe();
        await this.render();
      }
    }
  }
}
