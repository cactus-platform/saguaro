package tui

import (
	"image/color"

	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
)

// theme is every colour of the TUI. None is the only sign of anything: states
// also have a word.
type theme struct {
	strong, dim, key, tab, title lipgloss.Style
	good, bad, warn, accent      lipgloss.Style
	pick                         lipgloss.Style // the selected row
	box, panel, chosen           lipgloss.Style
	header                       lipgloss.Style
	lines                        []lipgloss.Style // of graphs
	line                         color.Color
	dark                         bool
}

func newTheme(dark bool) theme {
	pick := lipgloss.LightDark(dark)
	c := func(light, dark string) color.Color { return pick(lipgloss.Color(light), lipgloss.Color(dark)) }
	fg := func(light, dark string) lipgloss.Style { return lipgloss.NewStyle().Foreground(c(light, dark)) }
	accent, line := c("#1F7A4D", "#7BD88F"), c("#B8B8B8", "#4A4A4A")
	border := lipgloss.NewStyle().Border(lipgloss.RoundedBorder())
	t := theme{
		strong: lipgloss.NewStyle().Bold(true), dim: fg("#6B6B6B", "#8A8A8A"), accent: lipgloss.NewStyle().Foreground(accent),
		good: fg("#1F7A4D", "#7BD88F"), bad: fg("#B3261E", "#FF7B72"), warn: fg("#8A5A00", "#E3B341"),
		header: fg("#6B6B6B", "#8A8A8A"), line: line, dark: dark,
		box: border.BorderForeground(accent).Padding(0, 1), panel: border.BorderForeground(line), chosen: border.BorderForeground(accent),
		lines: []lipgloss.Style{fg("#1F7A4D", "#7BD88F"), fg("#B3261E", "#FF7B72"), fg("#1558B0", "#79B8FF")},
	}
	t.key = t.accent.Bold(true)
	t.tab, t.title, t.pick = t.key, t.key, t.key
	return t
}

// state colours a word that says how something is.
func (t theme) state(s string) string {
	switch s {
	case "ready", "ok", "active", "allowed":
		return t.good.Render(s)
	case "failed", "down", "interrupted", "refused", "disabled", "revoked":
		return t.bad.Render(s)
	case "building", "pending", "deploying":
		return t.warn.Render(s)
	}
	return clean(s)
}

// forms is the theme for huh.
func (t theme) forms() huh.Theme {
	return huh.ThemeFunc(func(dark bool) *huh.Styles {
		s := huh.ThemeBase(dark)
		for _, f := range []*huh.FieldStyles{&s.Focused, &s.Blurred} {
			f.Base = lipgloss.NewStyle()
			f.Description, f.Title = t.dim, t.strong
			f.ErrorMessage, f.ErrorIndicator = t.bad, t.bad
			f.SelectSelector, f.MultiSelectSelector = t.key.SetString("> "), t.key.SetString("> ")
			f.SelectedOption = t.accent
			f.SelectedPrefix, f.UnselectedPrefix = t.accent.SetString("[x] "), lipgloss.NewStyle().SetString("[ ] ")
			f.TextInput.Prompt, f.TextInput.Placeholder = t.key, t.dim
			f.FocusedButton = lipgloss.NewStyle().Reverse(true).Padding(0, 1)
			f.BlurredButton = t.dim.Padding(0, 1)
		}
		s.Focused.Title = t.key
		return s
	})
}
