package ircclient

import "strings"

type Message struct {
	Tags    map[string]string
	Prefix  string
	Command string
	Params  []string
}

func unescapeTagValue(v string) string {
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' && i+1 < len(v) {
			i++
			switch v[i] {
			case ':':
				b.WriteByte(';')
			case 's':
				b.WriteByte(' ')
			case '\\':
				b.WriteByte('\\')
			case 'r':
				b.WriteByte('\r')
			case 'n':
				b.WriteByte('\n')
			default:
				b.WriteByte(v[i])
			}
		} else {
			b.WriteByte(v[i])
		}
	}
	return b.String()
}

func ParseLine(line string) Message {
	line = strings.TrimRight(line, "\r\n")
	msg := Message{Tags: map[string]string{}}
	if strings.HasPrefix(line, "@") {
		sp := strings.IndexByte(line, ' ')
		if sp == -1 {
			return msg
		}
		for _, pair := range strings.Split(line[1:sp], ";") {
			if pair == "" {
				continue
			}
			k, v, ok := strings.Cut(pair, "=")
			if ok {
				msg.Tags[k] = unescapeTagValue(v)
			} else {
				msg.Tags[k] = ""
			}
		}
		line = strings.TrimLeft(line[sp+1:], " ")
	}
	if strings.HasPrefix(line, ":") {
		sp := strings.IndexByte(line, ' ')
		if sp == -1 {
			return msg
		}
		msg.Prefix = line[1:sp]
		line = strings.TrimLeft(line[sp+1:], " ")
	}
	if line == "" {
		return msg
	}
	sp := strings.IndexByte(line, ' ')
	if sp == -1 {
		msg.Command = strings.ToUpper(line)
		return msg
	}
	msg.Command = strings.ToUpper(line[:sp])
	rest := strings.TrimLeft(line[sp+1:], " ")
	for rest != "" {
		if strings.HasPrefix(rest, ":") {
			msg.Params = append(msg.Params, rest[1:])
			break
		}
		idx := strings.IndexByte(rest, ' ')
		if idx == -1 {
			msg.Params = append(msg.Params, rest)
			break
		}
		msg.Params = append(msg.Params, rest[:idx])
		rest = strings.TrimLeft(rest[idx+1:], " ")
	}
	return msg
}

func PrefixNick(prefix string) string {
	if nick, _, ok := strings.Cut(prefix, "!"); ok {
		return nick
	}
	return prefix
}
