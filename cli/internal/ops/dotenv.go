package ops

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Variable is a name and its value, which must not be shown.
type Variable struct{ Name, Value string }

// ParseEnv reads the usual syntax of .env files: comments, export, and values in
// quotes, which can span lines. Variables in values are not expanded. When a name
// comes twice, the last one counts. Errors never hold a value.
func ParseEnv(text string) ([]Variable, error) {
	text = strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")
	var out []Variable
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
		out = slices.DeleteFunc(out, func(v Variable) bool { return v.Name == name })
		out = append(out, Variable{name, value})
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

// MaxValue is the most bytes that a value can have.
const MaxValue = 64 << 10

var varName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// CheckVariables refuses what the API would, before the first one is sent.
func CheckVariables(vars []Variable) error {
	var problems []string
	for _, v := range vars {
		switch {
		case !varName.MatchString(v.Name):
			problems = append(problems, fmt.Sprintf("%q is not a name for a variable", v.Name))
		case strings.HasPrefix(strings.ToUpper(v.Name), "CACTUS_"):
			problems = append(problems, v.Name+" is reserved for Cactus")
		case v.Value == "":
			problems = append(problems, v.Name+" has no value")
		case len(v.Value) > MaxValue:
			problems = append(problems, fmt.Sprintf("the value of %s is longer than %d bytes", v.Name, MaxValue))
		}
	}
	if len(problems) == 0 {
		return nil
	}
	return errors.New(strings.Join(problems, ", "))
}
