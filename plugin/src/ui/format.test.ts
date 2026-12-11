import { describe, expect, it } from 'vitest';
import { formatBufferLabel, formatChatTranscript } from './format';

describe('Glasses formatting', () => {
  it('formats unread and mention badges', () => {
    expect(formatBufferLabel({ name: '#even', unread: 2, mention: true, messages: [] })).toBe('[2*] #even');
    expect(formatBufferLabel({ name: '#ops', unread: 1, mention: false, messages: [] })).toBe('[1] #ops');
    expect(formatBufferLabel({ name: '#general', unread: 0, mention: false, messages: [] })).toBe('#general');
  });

  it('formats chat transcript newest last and handles empty state', () => {
    expect(formatChatTranscript([])).toBe('(no messages yet)');
    const out = formatChatTranscript([
      { id: '1', sender: 'alice', text: 'hi', time: '' },
      { id: '2', sender: 'bob', text: 'yo', time: '' },
    ]);
    expect(out).toBe('<alice> hi\n<bob> yo');
  });

  it('truncates oldest messages to stay within maxChars on line boundaries', () => {
    const out = formatChatTranscript(
      [
        { id: '1', sender: 'a', text: '111', time: '' },
        { id: '2', sender: 'b', text: '222', time: '' },
        { id: '3', sender: 'c', text: '333', time: '' },
      ],
      15,
    );
    // "<a> 111\n<b> 222\n<c> 333" is 23 chars; "<b> 222\n<c> 333" is exactly 15 chars
    expect(out).toBe('<b> 222\n<c> 333');
    expect(out.length).toBeLessThanOrEqual(15);
  });

  it('slices tail of a single message exceeding maxChars', () => {
    const out = formatChatTranscript([{ id: '1', sender: 'alice', text: 'abcdefghij', time: '' }], 8);
    expect(out).toBe('cdefghij');
  });
});
