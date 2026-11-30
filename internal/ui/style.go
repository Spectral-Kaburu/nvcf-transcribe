// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

// Package ui renders terminal output with lipgloss: colored help, spinners and
// transcript panes. All styling degrades to plain text when output is not a TTY
// or the terminal has no color support.
package ui

import (
	"os"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// Palette holds the resolved colors for one render. Values are terminal-theme
// agnostic (hex + adaptive fallbacks) so they look right on dark and light.
type Palette struct {
	Accent  lipgloss.AdaptiveColor
	Second  lipgloss.AdaptiveColor
	Success lipgloss.AdaptiveColor
	Warning lipgloss.AdaptiveColor
	Error   lipgloss.AdaptiveColor
	Fg      lipgloss.AdaptiveColor
	Muted   lipgloss.AdaptiveColor
	Border  lipgloss.AdaptiveColor
	Surface lipgloss.AdaptiveColor
}

// DefaultPalette returns the standard color set.
func DefaultPalette() Palette {
	return Palette{
		Accent:  lipgloss.AdaptiveColor{Light: "#6C3FBF", Dark: "#A98BFF"},
		Second:  lipgloss.AdaptiveColor{Light: "#0B6E99", Dark: "#6FD3F7"},
		Success: lipgloss.AdaptiveColor{Light: "#1A7F52", Dark: "#5FE3A1"},
		Warning: lipgloss.AdaptiveColor{Light: "#9A6700", Dark: "#F5C542"},
		Error:   lipgloss.AdaptiveColor{Light: "#B3261E", Dark: "#FF7B72"},
		Fg:      lipgloss.AdaptiveColor{Light: "#1B1B1F", Dark: "#E6E6EA"},
		Muted:   lipgloss.AdaptiveColor{Light: "#5C5C66", Dark: "#9BA0AA"},
		Border:  lipgloss.AdaptiveColor{Light: "#C8C6CE", Dark: "#3A3B44"},
		Surface: lipgloss.AdaptiveColor{Light: "#F2F1F6", Dark: "#1E1F27"},
	}
}

// Theme bundles reusable lipgloss styles built from the palette.
type Theme struct {
	Palette Palette

	Title    lipgloss.Style
	Section  lipgloss.Style
	SectionH lipgloss.Style
	Label    lipgloss.Style
	Flag     lipgloss.Style
	Arg      lipgloss.Style
	Desc     lipgloss.Style
	Muted    lipgloss.Style
	Code     lipgloss.Style
	OK       lipgloss.Style
	Warn     lipgloss.Style
	Err      lipgloss.Style
	Panel    lipgloss.Style
	Bullet   lipgloss.Style
	Kbd      lipgloss.Style
	Spinner  lipgloss.Style
}

// NewTheme builds styles, disabling color when NO_COLOR is set or stdout is not
// a terminal so piped output stays clean.
func NewTheme(p Palette) *Theme {
	return newThemeFor(p, os.Stdout)
}

// NewStderrTheme builds styles keyed on stderr rather than stdout, so a
// progress or summary line written to stderr colors only when the user's
// terminal is actually on stderr. Without it, `speak --json > file` would leave
// ANSI codes in the file purely because the terminal still owns stderr.
func NewStderrTheme(p Palette) *Theme {
	return newThemeFor(p, os.Stderr)
}

// newThemeFor builds the styles with the color profile decided by f.
//
// The profile is forced, never auto-detected: termenv resolves one from the
// environment at init and lipgloss then declines to colorize with it, so both
// halves must be told explicitly. The choice is binary — termenv.TrueColor when
// f is a terminal the user may color, termenv.Ascii otherwise — which keeps
// NO_COLOR and non-TTY writers plain.
//
// The styles come from the process-wide default renderer rather than
// lipgloss.NewRenderer(f): a renderer constructed per file does not carry the
// profile into its styles on this lipgloss version, so the forced profile would
// be ignored and colors would leak into pipes.
func newThemeFor(p Palette, f *os.File) *Theme {
	profile := termenv.TrueColor
	if os.Getenv("NO_COLOR") != "" || !isTTY(f) {
		profile = termenv.Ascii
	}
	r := lipgloss.DefaultRenderer()
	r.SetColorProfile(profile)

	// Every style is bound to the same renderer: a style left on the default
	// renderer keeps the process-wide profile and would ignore the choice made
	// above, which is how colors previously leaked into pipes.
	style := func(build func(lipgloss.Style) lipgloss.Style) lipgloss.Style {
		return build(r.NewStyle())
	}
	return &Theme{
		Palette: p,

		Title: style(func(s lipgloss.Style) lipgloss.Style {
			return s.Bold(true).Foreground(p.Accent).MarginBottom(1)
		}),

		Section: style(func(s lipgloss.Style) lipgloss.Style {
			return s.Bold(true).Foreground(p.Second).MarginTop(1).MarginBottom(0)
		}),

		SectionH: style(func(s lipgloss.Style) lipgloss.Style {
			return s.Bold(true).
				Foreground(p.Accent).
				Border(lipgloss.RoundedBorder(), false, false, true, false).
				BorderForeground(p.Border).
				MarginTop(1).
				MarginBottom(1).
				PaddingBottom(0)
		}),

		Label: style(func(s lipgloss.Style) lipgloss.Style {
			return s.Foreground(p.Accent).Bold(true)
		}),

		Flag: style(func(s lipgloss.Style) lipgloss.Style {
			return s.Foreground(p.Success).Bold(true)
		}),

		Arg: style(func(s lipgloss.Style) lipgloss.Style {
			return s.Foreground(p.Warning).Italic(true)
		}),

		Desc: style(func(s lipgloss.Style) lipgloss.Style {
			return s.Foreground(p.Fg)
		}),

		Muted: style(func(s lipgloss.Style) lipgloss.Style {
			return s.Foreground(p.Muted)
		}),

		Code: style(func(s lipgloss.Style) lipgloss.Style {
			return s.Foreground(p.Second).Background(p.Surface).Padding(0, 1)
		}),

		OK: style(func(s lipgloss.Style) lipgloss.Style {
			return s.Foreground(p.Success).Bold(true)
		}),

		Warn: style(func(s lipgloss.Style) lipgloss.Style {
			return s.Foreground(p.Warning).Bold(true)
		}),

		Err: style(func(s lipgloss.Style) lipgloss.Style {
			return s.Foreground(p.Error).Bold(true)
		}),

		Panel: style(func(s lipgloss.Style) lipgloss.Style {
			return s.Border(lipgloss.RoundedBorder()).
				BorderForeground(p.Border).
				Padding(0, 1)
		}),

		Bullet: style(func(s lipgloss.Style) lipgloss.Style {
			return s.Foreground(p.Accent)
		}),

		Kbd: style(func(s lipgloss.Style) lipgloss.Style {
			return s.Foreground(p.Fg).
				Background(p.Surface).
				Padding(0, 1).
				Border(lipgloss.RoundedBorder()).
				BorderForeground(p.Border)
		}),

		Spinner: style(func(s lipgloss.Style) lipgloss.Style {
			return s.Foreground(p.Accent)
		}),
	}
}

// FlagLine renders one flag entry: colored flag name, argument placeholder and
// description, aligned in two columns when width > 0.
func (t *Theme) FlagLine(flag, arg, desc string, width int) string {
	name := t.Flag.Render(flag)
	if arg != "" {
		name += " " + t.Arg.Render(arg)
	}
	if width > len(stripANSI(name)) {
		name += spaces(width - len(stripANSI(name)))
	}
	return "  " + name + "  " + t.Desc.Render(desc)
}
