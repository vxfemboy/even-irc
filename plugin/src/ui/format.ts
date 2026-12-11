import type { BufferState, ChatEntry } from '../irc/store';

export function formatBufferLabel(b: BufferState): string {
  if (b.unread > 0 && b.mention) return `[${b.unread}*] ${b.name}`;
  if (b.unread > 0) return `[${b.unread}] ${b.name}`;
  return b.name;
}

export function formatChatTranscript(messages: ChatEntry[], maxChars = 1800): string {
  if (messages.length === 0) return '(no messages yet)';
  if (maxChars <= 0) return '';

  const kept: string[] = [];
  let total = 0;
  for (let i = messages.length - 1; i >= 0; i--) {
    const line = `<${messages[i].sender}> ${messages[i].text}`;
    const needed = kept.length === 0 ? line.length : line.length + 1;
    if (total + needed <= maxChars) {
      kept.push(line);
      total += needed;
    } else {
      if (kept.length === 0) {
        return line.slice(line.length - maxChars);
      }
      break;
    }
  }
  return kept.reverse().join('\n');
}
