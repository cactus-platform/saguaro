package cactus

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// IgnoreFile lists what an upload leaves out, in the syntax of .gitignore.
const IgnoreFile = ".cactusignore"

// secretRules leave out the files that usually hold secrets. IgnoreFile comes
// after them, so that "!.env" sends the file anyway.
const secretRules = ".env\n.env.*\n!.env.example\n!.env.sample\n!.env.template\n"

// rule is one line of an ignore file.
type rule struct {
	match   *regexp.Regexp
	keep    bool // the line starts with !
	dirOnly bool // the line ends with /
	why     Why
}

type rules []rule

// loadRules returns the rules for dir: the default ones, then those of its IgnoreFile.
func loadRules(dir string) (rules, error) {
	list, err := parseRules(secretRules, "(?i)", LeftSecret) // .ENV is the same file on many systems
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(dir, IgnoreFile))
	if errors.Is(err, fs.ErrNotExist) {
		return list, nil
	}
	if err != nil {
		return nil, err
	}
	own, err := parseRules(string(b), "", LeftIgnored)
	return append(list, own...), err
}

func parseRules(text, flags string, why Why) (rules, error) {
	var out rules
	text = strings.TrimPrefix(text, "\ufeff")
	n := 0
	for line := range strings.Lines(text) {
		n++
		line = trimSpaces(strings.TrimRight(line, "\r\n"))
		if line == "" || line[0] == '#' {
			continue
		}
		r := rule{why: why}
		if line[0] == '!' {
			r.keep, line = true, line[1:]
		}
		if strings.HasSuffix(line, "/") {
			r.dirOnly, line = true, strings.TrimSuffix(line, "/")
		}
		if line == "" {
			continue
		}
		anchored := strings.Contains(line, "/")
		expr := glob(strings.TrimPrefix(line, "/"))
		if !anchored {
			expr = "(?:.*/)?" + expr
		}
		var err error
		if r.match, err = regexp.Compile(flags + "^" + expr + "$"); err != nil {
			return nil, fmt.Errorf("%s, line %d: %q is not a pattern", IgnoreFile, n, line)
		}
		out = append(out, r)
	}
	return out, nil
}

// trimSpaces removes trailing spaces, except one written as "\ ".
func trimSpaces(s string) string {
	t := strings.TrimRight(s, " \t")
	if strings.HasSuffix(t, `\`) && len(t) < len(s) {
		return t + s[len(t):len(t)+1]
	}
	return t
}

// glob writes a pattern of .gitignore as a regular expression.
func glob(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); {
		rest := p[i:]
		start := i == 0 || p[i-1] == '/'
		switch {
		case start && strings.HasPrefix(rest, "**/"):
			b.WriteString("(?:.*/)?")
			i += 3
		case start && rest == "**":
			b.WriteString(".+")
			i += 2
		case rest[0] == '*':
			b.WriteString("[^/]*")
			i++
		case rest[0] == '?':
			b.WriteString("[^/]")
			i++
		case rest[0] == '[' && class(rest) > 0:
			n := class(rest)
			set := rest[1 : n-1]
			if set[0] == '!' {
				set = "^" + set[1:]
			}
			b.WriteString("[" + strings.ReplaceAll(set, "[", `\[`) + "]")
			i += n
		case rest[0] == '\\' && len(rest) > 1:
			b.WriteString(regexp.QuoteMeta(rest[1:2]))
			i += 2
		default:
			b.WriteString(regexp.QuoteMeta(rest[:1]))
			i++
		}
	}
	return b.String()
}

// class returns the length of the [...] that s starts with, or 0.
func class(s string) int {
	from := 1
	if len(s) > 1 && (s[1] == '!' || s[1] == '^') {
		from = 2
	}
	if len(s) <= from {
		return 0
	}
	if end := strings.IndexByte(s[from+1:], ']'); end >= 0 {
		return from + 1 + end + 1
	}
	return 0
}

// left says whether name, with slashes, is left out, and why. The last rule that
// matches wins.
func (rs rules) left(name string, dir bool) (Why, bool) {
	for i := len(rs) - 1; i >= 0; i-- {
		if r := rs[i]; (dir || !r.dirOnly) && r.match.MatchString(name) {
			return r.why, !r.keep
		}
	}
	return "", false
}
