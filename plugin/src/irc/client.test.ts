import { afterEach, describe, expect, it, vi } from 'vitest';
import { SojuClient } from './client';

class FakeWS {
  static instances: FakeWS[] = [];
  sent: string[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: string }) => void) | null = null;
  onclose: (() => void) | null = null;
  readyState = 1;
  constructor(public url: string) {
    FakeWS.instances.push(this);
  }
  send(data: string) {
    this.sent.push(data);
  }
  close() {
    this.readyState = 3;
    this.onclose?.();
  }
  emit(line: string) {
    this.onmessage?.({ data: line + '\r\n' });
  }
}

describe('SojuClient', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('completes CAP/SASL handshake and ingests PRIVMSG', () => {
    FakeWS.instances = [];
    const client = new SojuClient((url) => new FakeWS(url) as unknown as WebSocket);
    const onChange = vi.fn();
    const unsub = client.onStateChange(onChange);
    client.connect({ wsUrl: 'wss://irc.example.com/ws', username: 'alice', password: 'pw', nick: 'alice' });

    const ws = FakeWS.instances[0];
    ws.onopen?.();
    expect(ws.sent.some((s) => s.includes('CAP LS 302'))).toBe(true);

    ws.emit(':soju CAP * LS * :sasl chathistory');
    expect(ws.sent.some((s) => s.startsWith('CAP REQ'))).toBe(false);
    ws.emit(':soju CAP * LS :server-time message-tags echo-message read-marker soju.im/bouncer-networks');
    const reqLine = ws.sent.find((s) => s.startsWith('CAP REQ'));
    expect(reqLine?.trim()).toBe('CAP REQ :sasl chathistory server-time message-tags echo-message read-marker');
    expect(reqLine).not.toContain('soju.im/bouncer-networks');

    ws.emit(':soju CAP * ACK :sasl chathistory server-time message-tags echo-message read-marker');
    expect(ws.sent.some((s) => s.trim() === 'AUTHENTICATE PLAIN')).toBe(true);

    ws.emit('AUTHENTICATE +');
    expect(ws.sent.some((s) => s.trim() === `AUTHENTICATE ${btoa('\0alice\0pw')}`)).toBe(true);

    ws.emit(':soju 903 alice :SASL ok');
    expect(ws.sent.some((s) => s.trim() === 'CAP END')).toBe(true);

    ws.emit(':soju 001 alice :Welcome');
    expect(client.status).toBe('connected');

    ws.emit('@time=2026-12-10T10:00:00Z;msgid=m1 :bob!u@h PRIVMSG #even :hello alice');
    expect(client.store.getBuffer('#even')?.messages[0].text).toBe('hello alice');
    expect(onChange).toHaveBeenCalled();

    unsub();
    const callsBefore = onChange.mock.calls.length;
    ws.emit('@time=2026-12-10T10:01:00Z;msgid=m2 :bob!u@h PRIVMSG #even :second');
    expect(onChange.mock.calls.length).toBe(callsBefore);
  });

  it('handles PING, JOIN, DMs, CHATHISTORY batches, and MARKREAD', () => {
    FakeWS.instances = [];
    const client = new SojuClient((url) => new FakeWS(url) as unknown as WebSocket);
    client.connect({ wsUrl: 'wss://irc.example.com/ws', username: 'alice', password: 'pw', nick: 'alice' });
    const ws = FakeWS.instances[0];
    ws.onopen?.();
    ws.emit(':soju 001 alice :Welcome');

    ws.emit('PING :keepalive');
    expect(ws.sent.some((s) => s.trim() === 'PONG :keepalive')).toBe(true);

    ws.emit(':alice!u@h JOIN #even');
    expect(client.store.getBuffer('#even')).toBeDefined();

    ws.emit('@time=2026-12-10T10:00:00Z;msgid=dm1 :bob!u@h PRIVMSG alice :secret dm');
    expect(client.store.getBuffer('bob')?.messages[0].text).toBe('secret dm');
    expect(client.store.getBuffer('bob')?.mention).toBe(true);

    client.setActiveTarget('#even');
    client.requestLatestHistory('#even', 10);
    expect(ws.sent.some((s) => s.trim() === 'CHATHISTORY LATEST #even * 10')).toBe(true);

    ws.emit(':soju BATCH +b1 chathistory #even');
    ws.emit('@batch=b1;time=2026-12-10T09:58:00Z;msgid=h1 :carol!u@h PRIVMSG #even :old 1');
    ws.emit('@batch=b1;time=2026-12-10T09:59:00Z;msgid=h2 :carol!u@h PRIVMSG #even :old 2');
    ws.emit(':soju BATCH -b1');
    expect(client.store.getBuffer('#even')?.messages.map((m) => m.id)).toEqual(['h1', 'h2']);

    client.requestOlderHistory('#even', '2026-12-10T09:58:00Z', 15);
    expect(ws.sent.some((s) => s.trim() === 'CHATHISTORY BEFORE #even timestamp=2026-12-10T09:58:00Z 15')).toBe(true);

    client.sendPrivmsg('#even', 'hello world');
    expect(ws.sent.some((s) => s.trim() === 'PRIVMSG #even :hello world')).toBe(true);

    client.markRead('bob');
    expect(client.store.getBuffer('bob')?.unread).toBe(0);
    expect(ws.sent.some((s) => s.startsWith('MARKREAD bob timestamp='))).toBe(true);
  });

  it('reconnects with exponential backoff and stops on disconnect()', () => {
    vi.useFakeTimers();
    FakeWS.instances = [];
    const client = new SojuClient((url) => new FakeWS(url) as unknown as WebSocket);
    client.connect({ wsUrl: 'wss://irc.example.com/ws', username: 'alice', password: 'pw', nick: 'alice' });
    expect(FakeWS.instances.length).toBe(1);

    FakeWS.instances[0].onclose?.();
    expect(client.status).toBe('reconnecting');

    vi.advanceTimersByTime(999);
    expect(FakeWS.instances.length).toBe(1);
    vi.advanceTimersByTime(1);
    expect(FakeWS.instances.length).toBe(2);

    FakeWS.instances[1].onclose?.();
    vi.advanceTimersByTime(1999);
    expect(FakeWS.instances.length).toBe(2);
    vi.advanceTimersByTime(1);
    expect(FakeWS.instances.length).toBe(3);

    client.disconnect();
    expect(client.status).toBe('disconnected');
    vi.advanceTimersByTime(60000);
    expect(FakeWS.instances.length).toBe(3);
  });

  it('ignores events from superseded WebSocket instances after reconnect', () => {
    FakeWS.instances = [];
    const client = new SojuClient((url) => new FakeWS(url) as unknown as WebSocket);
    client.connect({ wsUrl: 'wss://irc.example.com/ws', username: 'alice', password: 'pw', nick: 'alice' });
    const first = FakeWS.instances[0];
    client.connect({ wsUrl: 'wss://irc.example.com/ws', username: 'alice', password: 'pw', nick: 'alice' });
    const second = FakeWS.instances[1];

    first.onclose?.();
    expect(client.status).toBe('connecting');
    second.onopen?.();
    second.emit(':soju 001 alice :Welcome');
    expect(client.status).toBe('connected');
  });

  it('negotiates draft capabilities and CAP=value tokens without requesting bouncer-networks', () => {
    FakeWS.instances = [];
    const client = new SojuClient((url) => new FakeWS(url) as unknown as WebSocket);
    client.connect({ wsUrl: 'wss://irc.example.com/ws', username: 'alice', password: 'pw', nick: 'alice' });
    const ws = FakeWS.instances[0];
    ws.onopen?.();
    ws.emit(':soju CAP * LS * :multi-prefix sasl=PLAIN,EXTERNAL draft/chathistory');
    ws.emit(':soju CAP * LS :server-time draft/read-marker soju.im/bouncer-networks');
    const reqLine = ws.sent.find((s) => s.startsWith('CAP REQ'));
    expect(reqLine?.trim()).toBe('CAP REQ :sasl draft/chathistory server-time draft/read-marker');
  });

  it('treats CAP NAK and SASL/auth failure numerics (902, 904, 905, 464) as terminal errors without reconnecting', () => {
    vi.useFakeTimers();
    for (const errLine of [
      ':soju CAP * NAK :sasl',
      ':soju 902 alice :Nick locked',
      ':soju 904 alice :SASL authentication failed',
      ':soju 905 alice :SASL message too long',
      ':soju 464 alice :Password incorrect',
    ]) {
      FakeWS.instances = [];
      const client = new SojuClient((url) => new FakeWS(url) as unknown as WebSocket);
      const onChange = vi.fn();
      client.onStateChange(onChange);
      client.connect({ wsUrl: 'wss://irc.example.com/ws', username: 'alice', password: 'pw', nick: 'alice' });
      const ws = FakeWS.instances[0];
      ws.onopen?.();
      ws.emit(errLine);

      expect(client.status).toBe('disconnected');
      expect(client.lastError).toBeTruthy();
      expect(onChange).toHaveBeenCalled();

      vi.advanceTimersByTime(60000);
      expect(FakeWS.instances.length).toBe(1);
    }
  });

  it('validates targets/nicks against IRC injection and returns boolean from sendPrivmsg', () => {
    FakeWS.instances = [];
    const client = new SojuClient((url) => new FakeWS(url) as unknown as WebSocket);

    // Offline sendPrivmsg returns false
    expect(client.sendPrivmsg('#even', 'offline msg')).toBe(false);

    // Invalid connect credentials do not open a WebSocket
    client.connect({ wsUrl: 'wss://irc.example.com/ws', username: 'bad user', password: 'pw', nick: 'alice' });
    expect(FakeWS.instances.length).toBe(0);
    expect(client.status).toBe('disconnected');
    expect(client.lastError).toBeTruthy();

    // Valid connect
    client.connect({ wsUrl: 'wss://irc.example.com/ws', username: 'alice', password: 'pw', nick: 'alice' });
    const ws = FakeWS.instances[0];
    ws.onopen?.();
    // Before 001 (still connecting), sendPrivmsg returns false
    expect(client.sendPrivmsg('#even', 'too early')).toBe(false);

    ws.emit(':soju 001 alice :Welcome');
    expect(client.status).toBe('connected');

    // CRLF in Whisper transcript is stripped to space on single line
    expect(client.sendPrivmsg('#even', 'hello\r\nQUIT :pwned')).toBe(true);
    expect(ws.sent.at(-1)?.trim()).toBe('PRIVMSG #even :hello QUIT :pwned');

    // Invalid targets are rejected
    expect(client.sendPrivmsg('#even\r\nQUIT', 'hi')).toBe(false);
    expect(client.sendPrivmsg('#even #other', 'hi')).toBe(false);
    expect(client.sendPrivmsg(':colon', 'hi')).toBe(false);
    expect(client.sendPrivmsg('#even', '\r\n')).toBe(false);

    // Invalid history/markread targets are ignored
    const sentCount = ws.sent.length;
    client.requestLatestHistory('#bad target');
    client.requestOlderHistory('#even', 'bad time');
    client.markRead('#bad\ntarget');
    expect(ws.sent.length).toBe(sentCount);

    // Closed socket returns false
    ws.readyState = 3;
    expect(client.sendPrivmsg('#even', 'socket closed')).toBe(false);
  });
});
