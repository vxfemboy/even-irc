import { parseIrcLine, prefixNick } from './parser';
import { ChatEntry, IrcStore } from './store';

export interface SojuConfig {
  wsUrl: string;
  username: string;
  password: string;
  nick: string;
}

export type ConnectionStatus = 'disconnected' | 'connecting' | 'connected' | 'reconnecting';

export function hasIrcControlChars(value: string): boolean {
  return /[\r\n\0]/.test(value);
}

export function isValidIrcToken(value: string): boolean {
  return value.length > 0 && !/[\r\n\0\s]/.test(value) && !value.startsWith(':');
}

export function sanitizeIrcText(value: string): string {
  return value.replace(/[\r\n\0]+/g, ' ');
}

function selectSupportedCaps(advertised: Set<string>): string[] {
  const req: string[] = [];
  if (advertised.has('sasl')) req.push('sasl');
  if (advertised.has('chathistory')) req.push('chathistory');
  else if (advertised.has('draft/chathistory')) req.push('draft/chathistory');
  if (advertised.has('server-time')) req.push('server-time');
  if (advertised.has('message-tags')) req.push('message-tags');
  if (advertised.has('echo-message')) req.push('echo-message');
  if (advertised.has('read-marker')) req.push('read-marker');
  else if (advertised.has('draft/read-marker')) req.push('draft/read-marker');
  return req;
}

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
  private _lastError: string | null = null;
  private activeTarget: string | null = null;
  private batches = new Map<string, { target: string; entries: ChatEntry[] }>();
  private advertisedCaps = new Set<string>();
  private ackedCaps = new Set<string>();
  private reconnectDelay = 1000;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private closedManually = false;

  constructor(private createWS: (url: string) => WebSocket = (url) => new WebSocket(url, ['text.ircv3.net'])) {}

  get status(): ConnectionStatus {
    return this._status;
  }

  get lastError(): string | null {
    return this._lastError;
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
    const nick = cfg.nick || cfg.username;
    if (
      hasIrcControlChars(cfg.wsUrl) ||
      !isValidIrcToken(cfg.username) ||
      !isValidIrcToken(nick) ||
      hasIrcControlChars(cfg.password)
    ) {
      this._lastError = 'Invalid IRC username, nick, or URL';
      this._status = 'disconnected';
      this.emit();
      return;
    }
    this.cfg = cfg;
    this.closedManually = false;
    this.reconnectDelay = 1000;
    this.openSocket('connecting');
  }

  private openSocket(nextStatus: ConnectionStatus): void {
    if (!this.cfg) return;
    this.batches.clear();
    this.advertisedCaps.clear();
    this.ackedCaps.clear();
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

  private failFatal(message: string): void {
    this._lastError = message;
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

  disconnect(): void {
    this._lastError = null;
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

  private sendRaw(line: string): boolean {
    if (hasIrcControlChars(line)) return false;
    if (this.ws && this.ws.readyState === 1) {
      this.ws.send(line + '\r\n');
      return true;
    }
    return false;
  }

  sendPrivmsg(target: string, text: string): boolean {
    if (this._status !== 'connected') return false;
    if (!isValidIrcToken(target)) return false;
    const cleanText = sanitizeIrcText(text);
    if (!cleanText.trim()) return false;
    return this.sendRaw(`PRIVMSG ${target} :${cleanText}`);
  }

  requestLatestHistory(target: string, limit = 25): void {
    if (!isValidIrcToken(target)) return;
    const safeLimit = Math.max(1, Math.floor(limit));
    this.sendRaw(`CHATHISTORY LATEST ${target} * ${safeLimit}`);
  }

  requestOlderHistory(target: string, beforeTime: string, limit = 25): void {
    if (!isValidIrcToken(target) || !isValidIrcToken(beforeTime)) return;
    const safeLimit = Math.max(1, Math.floor(limit));
    this.sendRaw(`CHATHISTORY BEFORE ${target} timestamp=${beforeTime} ${safeLimit}`);
  }

  markRead(target: string): void {
    if (!isValidIrcToken(target)) return;
    this.store.markRead(target);
    this.sendRaw(`MARKREAD ${target} timestamp=${new Date().toISOString()}`);
    this.emit();
  }

  private handleLine(raw: string): void {
    const m = parseIrcLine(raw);
    const selfNick = this.cfg?.nick || this.cfg?.username || '';
    switch (m.command) {
      case 'PING':
        if (m.params[0]) this.sendRaw(`PONG :${m.params[0].replace(/[\r\n\0]+/g, '')}`);
        break;
      case 'CAP': {
        const sub = (m.params[1] || '').toUpperCase();
        if (sub === 'LS') {
          const isMultiline = m.params[2] === '*';
          const capStr = isMultiline ? m.params[3] || '' : m.params[2] || '';
          for (const tok of capStr.split(/\s+/)) {
            if (!tok) continue;
            const eq = tok.indexOf('=');
            const name = eq === -1 ? tok : tok.slice(0, eq);
            if (name) this.advertisedCaps.add(name);
          }
          if (isMultiline) break;
          const reqCaps = selectSupportedCaps(this.advertisedCaps);
          if (reqCaps.length > 0) {
            this.sendRaw(`CAP REQ :${reqCaps.join(' ')}`);
          } else {
            this.sendRaw('CAP END');
          }
        } else if (sub === 'ACK') {
          const isMultiline = m.params[2] === '*';
          const ackStr = isMultiline ? m.params[3] || '' : m.params[2] || '';
          for (const tok of ackStr.split(/\s+/)) {
            if (tok) this.ackedCaps.add(tok);
          }
          if (isMultiline) break;
          if (this.ackedCaps.has('sasl')) {
            this.sendRaw('AUTHENTICATE PLAIN');
          } else {
            this.sendRaw('CAP END');
          }
        } else if (sub === 'NAK') {
          const rejected = (m.params[2] || '').trim();
          this.failFatal(rejected ? `CAP rejected: ${rejected}` : 'CAP negotiation failed');
        }
        break;
      }
      case 'AUTHENTICATE':
        if (m.params[0] === '+' && this.cfg) {
          const payload = encodeBase64Utf8(`\0${this.cfg.username}\0${this.cfg.password}`);
          this.sendRaw(`AUTHENTICATE ${payload}`);
        }
        break;
      case '903':
        this.sendRaw('CAP END');
        break;
      case '902':
      case '904':
      case '905':
      case '464': {
        const reason = m.params[m.params.length - 1] || 'Authentication failed';
        this.failFatal(`${reason} (${m.command})`);
        break;
      }
      case '001':
        this._lastError = null;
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
