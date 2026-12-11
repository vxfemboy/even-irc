import { describe, expect, it } from 'vitest';
import { parseIrcLine, prefixNick } from './parser';

describe('parseIrcLine', () => {
  it('parses IRCv3 tags, prefix, command, and trailing params', () => {
    const m = parseIrcLine('@time=2026-12-10T10:00:00Z;msgid=x1 :alice!u@h PRIVMSG #even :hello\\sworld');
    expect(m.tags.msgid).toBe('x1');
    expect(m.tags.time).toBe('2026-12-10T10:00:00Z');
    expect(prefixNick(m.prefix)).toBe('alice');
    expect(m.command).toBe('PRIVMSG');
    expect(m.params).toEqual(['#even', 'hello\\sworld']);
  });

  it('unescapes IRCv3 tag values and handles valueless tags', () => {
    const m = parseIrcLine('@a=hello\\sworld\\:1\\\\2\\r\\n;flag;b= :srv NOTICE * :ok');
    expect(m.tags).toEqual({
      a: 'hello world;1\\2\r\n',
      flag: '',
      b: '',
    });
    expect(m.prefix).toBe('srv');
    expect(prefixNick(m.prefix)).toBe('srv');
    expect(m.command).toBe('NOTICE');
    expect(m.params).toEqual(['*', 'ok']);
  });

  it('parses lines without tags or prefix and normalizes command case', () => {
    const ping = parseIrcLine('ping :tmi.twitch.tv\r\n');
    expect(ping).toEqual({
      tags: {},
      prefix: '',
      command: 'PING',
      params: ['tmi.twitch.tv'],
    });

    const auth = parseIrcLine('AUTHENTICATE +\r');
    expect(auth).toEqual({
      tags: {},
      prefix: '',
      command: 'AUTHENTICATE',
      params: ['+'],
    });
  });
});
