// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package ui

import (
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-isatty"
)

func isTTY(f *os.File) bool {
	return isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd())
}

func spaces(n int) string { return strings.Repeat(" ", n) }

// stripANSI removes SGR sequences so string width can be measured for column
// alignment.
func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && !isTerminator(s[j]) {
				j++
			}
			if j < len(s) {
				j++
			}
			i = j
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func isTerminator(c byte) bool { return c >= 0x40 && c <= 0x7e }

// TermWidth returns the current terminal width capped to [min, max], used to
// wrap long help descriptions and transcripts.
func TermWidth(min, max int) int {
	w := lipgloss.Width("")
	if !isTTY(os.Stdout) {
		if min > 0 {
			return min
		}
		return 80
	}
	if w == 0 {
		w = 80
	}
	if w < min {
		w = min
	}
	if max > 0 && w > max {
		w = max
	}
	return w
}

// Wrap hard-wraps text to width, preserving explicit newlines.
func Wrap(text string, width int) string {
	if width <= 0 {
		return text
	}
	var out []string
	for _, line := range strings.Split(text, "\n") {
		for len(line) > width {
			// Break at the last space before the limit, else hard break.
			cut := width
			if sp := strings.LastIndex(line[:width], " "); sp > 0 {
				cut = sp
			}
			out = append(out, line[:cut])
			line = line[cut:]
			if len(line) > 0 && line[0] == ' ' {
				line = line[1:]
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}
