import { describe, expect, it } from 'vitest';
import { IrcStore } from './store';

describe('IrcStore', () => {
  it('keeps list order current across arrivals, mentions, read markers and history', () => {
    const st = new IrcStore();
    const names = () => st.getSortedBuffers().map((b) => b.name);
    const entry = { id: '1', sender: 'bob', text: 'hi', time: '2026-12-10T10:00:00Z' };
    st.ensureBuffer('#z');
    st.ensureBuffer('#a');
    expect(names()).toEqual(['#a', '#z']);
    st.prependHistory('#m', [entry]);
    expect(names()).toEqual(['#a', '#m', '#z']);
    st.addMessage('#z', entry, 'alice', null);
    expect(names()).toEqual(['#z', '#a', '#m']);
    st.addMessage('#m', { ...entry, id: '2' }, 'alice', null);
    expect(names()).toEqual(['#m', '#z', '#a']);
    st.addMessage('#z', { ...entry, text: 'alice!' }, 'alice', null);
    expect(names()).toEqual(['#m', '#z', '#a']);
    st.addMessage('#z', { ...entry, id: '3', text: 'alice!' }, 'alice', null);
    expect(names()).toEqual(['#z', '#m', '#a']);
    st.markRead('#z');
    expect(names()).toEqual(['#m', '#a', '#z']);
    st.markRead('#m');
    expect(names()).toEqual(['#a', '#m', '#z']);
  });

  it('returns independent arrays with live buffer names and flags', () => {
    const st = new IrcStore();
    const z = st.ensureBuffer('#z');
    const a = st.ensureBuffer('#a');
    const m = st.ensureBuffer('#m');
    st.getSortedBuffers().reverse();
    expect(st.getSortedBuffers()).toEqual([a, m, z]);
    z.name = '#b';
    expect(st.getSortedBuffers()).toEqual([a, z, m]);
    m.mention = true;
    z.mention = true;
    m.unread = 1;
    a.unread = 1;
    expect(st.getSortedBuffers()).toEqual([m, z, a]);
  });

  it('preserves insertion order for tied names after a rename and more joins', () => {
    const st = new IrcStore();
    const first = st.ensureBuffer('#z');
    const second = st.ensureBuffer('#a');
    expect(st.getSortedBuffers()[0]).toBe(second);

    first.name = '#a';
    const last = st.ensureBuffer('#m');
    const sorted = st.getSortedBuffers();
    expect(sorted).toHaveLength(3);
    expect(sorted[0]).toBe(first);
    expect(sorted[1]).toBe(second);
    expect(sorted[2]).toBe(last);

    second.unread = 1;
    expect(st.getSortedBuffers()[0]).toBe(second);
    st.markRead('#a');
    expect(st.getSortedBuffers()[0]).toBe(first);
  });

  it('sorts mentions first, then unreads, then alphabetical, and caps at 200 messages', () => {
    const st = new IrcStore();
    st.addMessage('#zeta', { id: '1', sender: 'bob', text: 'hi', time: '2026-12-10T10:00:00Z' }, 'alice', null);
    st.addMessage('#ops', { id: '2', sender: 'carol', text: 'ping alice!', time: '2026-12-10T10:01:00Z' }, 'alice', null);
    st.addMessage('#alpha', { id: '3', sender: 'alice', text: 'own msg', time: '2026-12-10T10:02:00Z' }, 'alice', '#alpha');

    const sorted = st.getSortedBuffers();
    expect(sorted.map((b) => b.name)).toEqual(['#ops', '#zeta', '#alpha']);
    expect(sorted[0].mention).toBe(true);
    expect(sorted[1].unread).toBe(1);
    expect(sorted[2].unread).toBe(0);

    for (let i = 0; i < 250; i++) {
      st.addMessage('#flood', { id: `m-${i}`, sender: 'bob', text: `msg ${i}`, time: '2026-12-10T10:00:00Z' }, 'alice', '#flood');
    }
    const flood = st.getBuffer('#flood');
    expect(flood?.messages.length).toBe(200);
    expect(flood?.messages[0].id).toBe('m-50');
    expect(flood?.messages[199].id).toBe('m-249');
  });

  it('deduplicates messages, prepends history, and clears unread/mention on markRead', () => {
    const st = new IrcStore();
    st.addMessage('#even', { id: 'm2', sender: 'bob', text: 'hey alice', time: '2026-12-10T10:02:00Z' }, 'alice', null);
    st.addMessage('#even', { id: 'm2', sender: 'bob', text: 'hey alice', time: '2026-12-10T10:02:00Z' }, 'alice', null);
    expect(st.getBuffer('#even')?.messages.length).toBe(1);
    expect(st.getBuffer('#even')?.unread).toBe(1);
    expect(st.getBuffer('#even')?.mention).toBe(true);

    st.prependHistory('#even', [
      { id: 'm1', sender: 'carol', text: 'older', time: '2026-12-10T10:01:00Z' },
      { id: 'm2', sender: 'bob', text: 'duplicate', time: '2026-12-10T10:02:00Z' },
    ]);
    expect(st.getBuffer('#even')?.messages.map((m) => m.id)).toEqual(['m1', 'm2']);

    st.markRead('#even');
    expect(st.getBuffer('#even')?.unread).toBe(0);
    expect(st.getBuffer('#even')?.mention).toBe(false);
  });

  it('handles activeTarget, IRC nick mention boundaries, empty selfNick, and DM mentions', () => {
    const st = new IrcStore();
    st.addMessage('#even', { id: '1', sender: 'bob', text: 'hi alice[bot]', time: '2026-12-10T10:00:00Z' }, 'alice[bot]', '#even');
    expect(st.getBuffer('#even')?.unread).toBe(0);
    expect(st.getBuffer('#even')?.mention).toBe(false);

    st.addMessage('#ops', { id: '2', sender: 'bob', text: 'ping alice[bot]?', time: '2026-12-10T10:01:00Z' }, 'alice[bot]', '#even');
    expect(st.getBuffer('#ops')?.unread).toBe(1);
    expect(st.getBuffer('#ops')?.mention).toBe(true);

    st.addMessage('#brackets', { id: '3', sender: 'bob', text: 'hey [alice]!', time: '2026-12-10T10:01:00Z' }, '[alice]', '#even');
    expect(st.getBuffer('#brackets')?.mention).toBe(true);

    st.addMessage('#falsepos', { id: '4', sender: 'bob', text: 'alice[bot] joined', time: '2026-12-10T10:01:00Z' }, 'alice', '#even');
    expect(st.getBuffer('#falsepos')?.mention).toBe(false);

    st.addMessage('#emptynick', { id: '5', sender: 'bob', text: 'hello world', time: '2026-12-10T10:01:00Z' }, '', '#even');
    expect(st.getBuffer('#emptynick')?.mention).toBe(false);

    st.addMessage('bob', { id: '6', sender: 'bob', text: 'secret dm without nick', time: '2026-12-10T10:02:00Z' }, 'alice', '#even');
    expect(st.getBuffer('bob')?.unread).toBe(1);
    expect(st.getBuffer('bob')?.mention).toBe(true);
  });

  it('merges history chronologically for both CHATHISTORY BEFORE and reconnect LATEST', () => {
    const st = new IrcStore();
    st.addMessage('#even', { id: 'm2', sender: 'bob', text: 'mid', time: '2026-12-10T10:02:00Z' }, 'alice', '#even');

    st.prependHistory('#even', [
      { id: 'm0', sender: 'bob', text: 'oldest', time: '2026-12-10T10:00:00Z' },
      { id: 'm1', sender: 'bob', text: 'older', time: '2026-12-10T10:01:00Z' },
    ]);
    expect(st.getBuffer('#even')?.messages.map((m) => m.id)).toEqual(['m0', 'm1', 'm2']);

    st.prependHistory('#even', [
      { id: 'm3', sender: 'carol', text: 'newer after reconnect', time: '2026-12-10T10:03:00Z' },
      { id: 'm4', sender: 'carol', text: 'newest after reconnect', time: '2026-12-10T10:04:00Z' },
    ]);
    expect(st.getBuffer('#even')?.messages.map((m) => m.id)).toEqual(['m0', 'm1', 'm2', 'm3', 'm4']);
  });
});
