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
    expect(ws.sent.some((s) => s.includes('CAP REQ :sasl chathistory server-time message-tags echo-message read-marker soju.im/bouncer-networks'))).toBe(true);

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
});
