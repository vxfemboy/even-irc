export interface ChatEntry {
  id: string;
  sender: string;
  text: string;
  time: string;
}

export interface BufferState {
  name: string;
  unread: number;
  mention: boolean;
  messages: ChatEntry[];
}

const MAX_MESSAGES = 200;

export class IrcStore {
  private buffers = new Map<string, BufferState>();

  ensureBuffer(name: string): BufferState {
    let b = this.buffers.get(name);
    if (!b) {
      b = { name, unread: 0, mention: false, messages: [] };
      this.buffers.set(name, b);
    }
    return b;
  }

  addMessage(target: string, entry: ChatEntry, selfNick: string, activeTarget: string | null): void {
    const b = this.ensureBuffer(target);
    if (entry.id && b.messages.some((m) => m.id === entry.id)) return;
    b.messages.push(entry);
    if (b.messages.length > MAX_MESSAGES) {
      b.messages.splice(0, b.messages.length - MAX_MESSAGES);
    }
    const isSelf = selfNick !== '' && entry.sender.toLowerCase() === selfNick.toLowerCase();
    if (!isSelf && activeTarget !== target) {
      b.unread += 1;
      const isDm =
        (!target.startsWith('#') && !target.startsWith('&')) ||
        (selfNick !== '' && target.toLowerCase() === selfNick.toLowerCase());
      if (isDm) {
        b.mention = true;
      } else if (selfNick !== '') {
        const escaped = selfNick.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
        const re = new RegExp(
          `(?:^|[^a-zA-Z0-9_\\[\\]\\\\\`^{}|-])${escaped}(?=$|[^a-zA-Z0-9_\\[\\]\\\\\`^{}|-])`,
          'i',
        );
        if (re.test(entry.text)) {
          b.mention = true;
        }
      }
    }
  }

  prependHistory(target: string, entries: ChatEntry[]): void {
    const b = this.ensureBuffer(target);
    const existing = new Set(b.messages.map((m) => m.id).filter(Boolean));
    const fresh = entries.filter((e) => !e.id || !existing.has(e.id));
    if (fresh.length === 0) return;
    const combined = [...fresh, ...b.messages];
    if (combined.every((e) => Boolean(e.time))) {
      combined.sort((x, y) => {
        const tx = Date.parse(x.time);
        const ty = Date.parse(y.time);
        if (!Number.isNaN(tx) && !Number.isNaN(ty)) return tx - ty;
        return x.time < y.time ? -1 : x.time > y.time ? 1 : 0;
      });
    }
    b.messages = combined.slice(-MAX_MESSAGES);
  }

  markRead(target: string): void {
    const b = this.buffers.get(target);
    if (b) {
      b.unread = 0;
      b.mention = false;
    }
  }

  getBuffer(name: string): BufferState | undefined {
    return this.buffers.get(name);
  }

  getSortedBuffers(): BufferState[] {
    return Array.from(this.buffers.values()).sort((a, b) => {
      if (a.mention !== b.mention) return a.mention ? -1 : 1;
      if ((a.unread > 0) !== (b.unread > 0)) return a.unread > 0 ? -1 : 1;
      return a.name.localeCompare(b.name);
    });
  }
}
