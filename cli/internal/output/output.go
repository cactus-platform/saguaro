// Package output writes results for people (tables, colour) and for programs (JSON).
package output

import (
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Printer writes results. Terminal adds headers to tables, and Color colours:
// without them the output is stable, to be read by other programs.
type Printer struct {
	W        io.Writer
	Terminal bool
	Color    bool
}

// JSON writes v. A nil list is written as [].
func (p Printer) JSON(v any) error {
	if r := reflect.ValueOf(v); r.Kind() == reflect.Slice && r.IsNil() {
		v = []any{}
	}
	e := json.NewEncoder(p.W)
	e.SetIndent("", "  ")
	e.SetEscapeHTML(false)
	return e.Encode(v)
}

// Clean removes what could control the terminal from text that others wrote, such
// as logs and the output of builds. Tabs become spaces, and lines stay.
func Clean(s string) string {
	s = ansi.Strip(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\t", "    "))
	return strings.Map(func(r rune) rune {
		if r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)) {
			return -1
		}
		return r
	}, s)
}

// State is a cell coloured by what it says.
type State string

var colors = map[State]string{
	"ready": "32", "active": "32", "allowed": "32",
	"succeeded": "32", "running": "33", "waiting": "33", "canceled": "31",
	"ok": "32", "down": "31", "interrupted": "31",
	"failed": "31", "refused": "31", "disabled": "31", "revoked": "31",
	"building": "33", "pending": "33", "deploying": "33",
}

// State writes s with its colour.
func (p Printer) State(s State) string {
	if c := colors[s]; c != "" && p.Color {
		return "\x1b[" + c + "m" + string(s) + "\x1b[0m"
	}
	return string(s)
}

// List writes rows in aligned columns, without a header.
func (p Printer) List(rows [][]any) error {
	if len(rows) == 0 {
		return nil
	}
	p.Terminal = false
	return p.Table(make([]string, len(rows[0])), rows)
}

// Table writes rows in aligned columns.
func (p Printer) Table(header []string, rows [][]any) error {
	if len(rows) == 0 {
		return nil
	}
	width := make([]int, len(header))
	measure := func(i int, s string) { width[i] = max(width[i], utf8.RuneCountInString(s)) }
	if p.Terminal {
		for i, h := range header {
			measure(i, h)
		}
	}
	for _, row := range rows {
		for i, c := range row {
			measure(i, fmt.Sprint(c))
		}
	}
	var b strings.Builder
	line := func(cells []any) {
		var l strings.Builder
		for i, c := range cells {
			plain := fmt.Sprint(c)
			if s, ok := c.(State); ok {
				l.WriteString(p.State(s))
			} else {
				l.WriteString(plain)
			}
			l.WriteString(strings.Repeat(" ", width[i]-utf8.RuneCountInString(plain)+2))
		}
		b.WriteString(strings.TrimRight(l.String(), " ") + "\n")
	}
	if p.Terminal {
		cells := make([]any, len(header))
		for i, h := range header {
			cells[i] = h
		}
		line(cells)
	}
	for _, row := range rows {
		line(row)
	}
	_, err := io.WriteString(p.W, b.String())
	return err
}
