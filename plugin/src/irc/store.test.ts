import { describe, expect, it } from 'vitest';
import { IrcStore } from './store';

describe('IrcStore', () => {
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

  it('does not increment unread for activeTarget and escapes special regex chars in selfNick', () => {
    const st = new IrcStore();
    st.addMessage('#even', { id: '1', sender: 'bob', text: 'hi alice[bot]', time: '2026-12-10T10:00:00Z' }, 'alice[bot]', '#even');
    expect(st.getBuffer('#even')?.unread).toBe(0);
    expect(st.getBuffer('#even')?.mention).toBe(false);

    st.addMessage('#ops', { id: '2', sender: 'bob', text: 'ping alice[bot]?', time: '2026-12-10T10:01:00Z' }, 'alice[bot]', '#even');
    expect(st.getBuffer('#ops')?.unread).toBe(1);
    expect(st.getBuffer('#ops')?.mention).toBe(false);
  });
});
