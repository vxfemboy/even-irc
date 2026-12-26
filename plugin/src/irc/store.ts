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
  private alphabetical: { name: string; buffer: BufferState }[] = [];
  private needsSort = false;

  ensureBuffer(name: string): BufferState {
    let b = this.buffers.get(name);
    if (!b) {
      b = { name, unread: 0, mention: false, messages: [] };
      this.buffers.set(name, b);
      this.alphabetical.push({ name, buffer: b });
      this.needsSort = true;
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
    // A rename can create a tie. Restore insertion order before the stable sort.
    if (this.alphabetical.some(({ name, buffer }) => name !== buffer.name)) {
      this.alphabetical = Array.from(this.buffers.values(), (buffer) => ({ name: buffer.name, buffer }));
      this.needsSort = true;
    }
    if (this.needsSort) {
      this.alphabetical.sort((a, b) => a.name.localeCompare(b.name));
      this.needsSort = false;
    }
    const groups: BufferState[][] = [[], [], [], []];
    for (const { buffer } of this.alphabetical) {
      const priority = (buffer.mention ? 0 : 2) + (buffer.unread > 0 ? 0 : 1);
      groups[priority].push(buffer);
    }
    return groups[0].concat(groups[1], groups[2], groups[3]);
  }
}
