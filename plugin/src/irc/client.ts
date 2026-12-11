import { parseIrcLine, prefixNick } from './parser';
import { ChatEntry, IrcStore } from './store';

export interface SojuConfig {
  wsUrl: string;
  username: string;
  password: string;
  nick: string;
}

export type ConnectionStatus = 'disconnected' | 'connecting' | 'connected' | 'reconnecting';

function encodeBase64Utf8(input: string): string {
  const bytes = new TextEncoder().encode(input);
  let binary = '';
  for (const byte of bytes) {
    binary += String.fromCharCode(byte);
  }
  return btoa(binary);
}

export class SojuClient {
  readonly store = new IrcStore();
  private ws: WebSocket | null = null;
  private cfg: SojuConfig | null = null;
  private listeners = new Set<() => void>();
  private _status: ConnectionStatus = 'disconnected';
  private activeTarget: string | null = null;
  private batches = new Map<string, { target: string; entries: ChatEntry[] }>();
  private reconnectDelay = 1000;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private closedManually = false;

  constructor(private createWS: (url: string) => WebSocket = (url) => new WebSocket(url, ['text.ircv3.net'])) {}

  get status(): ConnectionStatus {
    return this._status;
  }

  setActiveTarget(target: string | null): void {
    this.activeTarget = target;
    if (target) this.store.markRead(target);
    this.emit();
  }

  onStateChange(cb: () => void): () => void {
    this.listeners.add(cb);
    return () => {
      this.listeners.delete(cb);
    };
  }

  private emit(): void {
    for (const cb of this.listeners) cb();
  }

  connect(cfg: SojuConfig): void {
    this.disconnect();
    this.cfg = cfg;
    this.closedManually = false;
    this.reconnectDelay = 1000;
    this.openSocket('connecting');
  }

  private openSocket(nextStatus: ConnectionStatus): void {
    if (!this.cfg) return;
    this.batches.clear();
    this._status = nextStatus;
    this.emit();
    const ws = this.createWS(this.cfg.wsUrl);
    this.ws = ws;

    ws.onopen = () => {
      if (this.ws !== ws) return;
      this.sendRaw('CAP LS 302');
      this.sendRaw(`NICK ${this.cfg!.nick || this.cfg!.username}`);
      this.sendRaw(`USER ${this.cfg!.username} 0 * :${this.cfg!.username}`);
    };

    ws.onmessage = (ev) => {
      if (this.ws !== ws) return;
      const text = typeof ev.data === 'string' ? ev.data : '';
      for (const raw of text.split(/\r?\n/)) {
        if (raw.trim()) this.handleLine(raw);
      }
    };

    ws.onclose = () => {
      if (this.ws !== ws) return;
      if (this.closedManually) {
        this._status = 'disconnected';
        this.emit();
        return;
      }
      this._status = 'reconnecting';
      this.emit();
      this.reconnectTimer = setTimeout(() => {
        this.reconnectTimer = null;
        this.reconnectDelay = Math.min(this.reconnectDelay * 2, 30000);
        this.openSocket('reconnecting');
      }, this.reconnectDelay);
    };
  }

  disconnect(): void {
    this.closedManually = true;
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    const oldWs = this.ws;
    this.ws = null;
    oldWs?.close();
    this._status = 'disconnected';
    this.emit();
  }

  private sendRaw(line: string): void {
    if (this.ws && this.ws.readyState === 1) {
      this.ws.send(line + '\r\n');
    }
  }

  sendPrivmsg(target: string, text: string): void {
    this.sendRaw(`PRIVMSG ${target} :${text}`);
  }

  requestLatestHistory(target: string, limit = 25): void {
    this.sendRaw(`CHATHISTORY LATEST ${target} * ${limit}`);
  }

  requestOlderHistory(target: string, beforeTime: string, limit = 25): void {
    this.sendRaw(`CHATHISTORY BEFORE ${target} timestamp=${beforeTime} ${limit}`);
  }

  markRead(target: string): void {
    this.store.markRead(target);
    this.sendRaw(`MARKREAD ${target} timestamp=${new Date().toISOString()}`);
    this.emit();
  }

  private handleLine(raw: string): void {
    const m = parseIrcLine(raw);
    const selfNick = this.cfg?.nick || this.cfg?.username || '';
    switch (m.command) {
      case 'PING':
        if (m.params[0]) this.sendRaw(`PONG :${m.params[0]}`);
        break;
      case 'CAP':
        if (m.params[1] === 'LS' && m.params[2] !== '*') {
          this.sendRaw('CAP REQ :sasl chathistory server-time message-tags echo-message read-marker soju.im/bouncer-networks');
        } else if (m.params[1] === 'ACK') {
          this.sendRaw('AUTHENTICATE PLAIN');
        }
        break;
      case 'AUTHENTICATE':
        if (m.params[0] === '+' && this.cfg) {
          const payload = encodeBase64Utf8(`\0${this.cfg.username}\0${this.cfg.password}`);
          this.sendRaw(`AUTHENTICATE ${payload}`);
        }
        break;
      case '903':
        this.sendRaw('CAP END');
        break;
      case '001':
        this._status = 'connected';
        this.reconnectDelay = 1000;
        if (this.activeTarget) this.requestLatestHistory(this.activeTarget);
        this.emit();
        break;
      case 'JOIN':
        if (m.params[0]) {
          this.store.ensureBuffer(m.params[0]);
          this.emit();
        }
        break;
      case 'BATCH': {
        const ref = m.params[0] || '';
        if (ref.startsWith('+') && m.params[1] === 'chathistory') {
          this.batches.set(ref.slice(1), { target: m.params[2] || '', entries: [] });
        } else if (ref.startsWith('-')) {
          const b = this.batches.get(ref.slice(1));
          if (b) {
            this.store.prependHistory(b.target, b.entries);
            this.batches.delete(ref.slice(1));
            this.emit();
          }
        }
        break;
      }
      case 'PRIVMSG': {
        if (m.params.length < 2) break;
        const sender = prefixNick(m.prefix);
        const rawTarget = m.params[0];
        const target = rawTarget.toLowerCase() === selfNick.toLowerCase() ? sender : rawTarget;
        const entry: ChatEntry = {
          id: m.tags.msgid || `${m.tags.time || Date.now()}-${sender}-${m.params[1].slice(0, 16)}`,
          sender,
          text: m.params[1],
          time: m.tags.time || new Date().toISOString(),
        };
        const batchId = m.tags.batch;
        if (batchId && this.batches.has(batchId)) {
          this.batches.get(batchId)!.entries.push(entry);
        } else {
          this.store.addMessage(target, entry, selfNick, this.activeTarget);
          this.emit();
        }
        break;
      }
    }
  }
}
