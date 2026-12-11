export interface IrcMessage {
  tags: Record<string, string>;
  prefix: string;
  command: string;
  params: string[];
}

function unescapeTag(value: string): string {
  return value.replace(/\\(.)/g, (_, ch: string) => {
    switch (ch) {
      case ':':
        return ';';
      case 's':
        return ' ';
      case '\\':
        return '\\';
      case 'r':
        return '\r';
      case 'n':
        return '\n';
      default:
        return ch;
    }
  });
}

export function parseIrcLine(raw: string): IrcMessage {
  let line = raw.replace(/[\r\n]+$/, '');
  const tags: Record<string, string> = {};
  let prefix = '';

  if (line.startsWith('@')) {
    const sp = line.indexOf(' ');
    if (sp === -1) return { tags, prefix, command: '', params: [] };
    for (const part of line.slice(1, sp).split(';')) {
      if (!part) continue;
      const eq = part.indexOf('=');
      if (eq === -1) tags[part] = '';
      else tags[part.slice(0, eq)] = unescapeTag(part.slice(eq + 1));
    }
    line = line.slice(sp + 1).trimStart();
  }

  if (line.startsWith(':')) {
    const sp = line.indexOf(' ');
    if (sp === -1) return { tags, prefix, command: '', params: [] };
    prefix = line.slice(1, sp);
    line = line.slice(sp + 1).trimStart();
  }

  const sp = line.indexOf(' ');
  const command = (sp === -1 ? line : line.slice(0, sp)).toUpperCase();
  const params: string[] = [];
  let rest = sp === -1 ? '' : line.slice(sp + 1).trimStart();

  while (rest.length > 0) {
    if (rest.startsWith(':')) {
      params.push(rest.slice(1));
      break;
    }
    const nextSp = rest.indexOf(' ');
    if (nextSp === -1) {
      params.push(rest);
      break;
    }
    params.push(rest.slice(0, nextSp));
    rest = rest.slice(nextSp + 1).trimStart();
  }

  return { tags, prefix, command, params };
}

export function prefixNick(prefix: string): string {
  const idx = prefix.indexOf('!');
  return idx === -1 ? prefix : prefix.slice(0, idx);
}
