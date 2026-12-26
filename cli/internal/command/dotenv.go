package command

import (
	"fmt"
	"slices"
	"strings"
)

type variable struct{ Name, Value string }

// parseEnv reads the usual syntax of .env files: comments, export, and values in
// quotes, which can span lines. Variables in values are not expanded. When a name
// comes twice, the last one counts. Errors never hold a value.
func parseEnv(text string) ([]variable, error) {
	text = strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")
	var out []variable
	for line := 1; text != ""; {
		start := line
		row, rest, _ := strings.Cut(text, "\n")
		line++
		trimmed := strings.TrimSpace(row)
		if trimmed == "" || trimmed[0] == '#' {
			text = rest
			continue
		}
		name, value, ok := strings.Cut(row, "=")
		name = strings.TrimSpace(name)
		if after, found := strings.CutPrefix(name, "export"); found && after != strings.TrimLeft(after, " \t") {
			name = strings.TrimSpace(after)
		}
		if !ok || name == "" || strings.ContainsAny(name, " \t'\"") {
			return nil, fmt.Errorf("line %d is not NAME=value", start)
		}
		value = strings.TrimLeft(value, " \t")
		if value != "" && (value[0] == '"' || value[0] == '\'') {
			from := strings.TrimLeft(text[strings.Index(text, "=")+1:], " \t") // the value and what follows it
			v, n := unquote(from)
			if n < 0 {
				return nil, fmt.Errorf("line %d: the quote of %s is never closed", start, name)
			}
			tail, after, _ := strings.Cut(from[n:], "\n")
			if tail = strings.TrimSpace(tail); tail != "" && tail[0] != '#' {
				return nil, fmt.Errorf("line %d: there is text after the quoted value of %s", start, name)
			}
			line += strings.Count(from[:n], "\n")
			value, rest = v, after
		} else {
			if value != "" && value[0] == '#' {
				value = ""
			}
			for i := 1; i < len(value); i++ {
				if value[i] == '#' && (value[i-1] == ' ' || value[i-1] == '\t') {
					value = value[:i]
					break
				}
			}
			value = strings.TrimSpace(value)
		}
		out = slices.DeleteFunc(out, func(v variable) bool { return v.Name == name })
		out = append(out, variable{name, value})
		text = rest
	}
	return out, nil
}

// unquote reads the quoted text that s starts with, and returns its length with
// the quotes, or -1 when it does not end.
func unquote(s string) (string, int) {
	quote := s[0]
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch c := s[i]; {
		case c == quote:
			return b.String(), i + 1
		case c == '\\' && quote == '"' && i+1 < len(s):
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '"', '\\', '$', '`':
				b.WriteByte(s[i])
			default:
				b.WriteByte('\\')
				b.WriteByte(s[i])
			}
		default:
			b.WriteByte(c)
		}
	}
	return "", -1
}
