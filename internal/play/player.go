// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

// Package play invokes an external audio player for synthesized WAV output.
// Spawning a standard CLI player keeps the binary free of cgo audio bindings
// and works across ALSA, PulseAudio and PipeWire without compile-time linkage.
package play

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// Encoding names a supported output container.
type Encoding string

const (
	// PCMLinear is the default: a WAV file wrapping 16-bit PCM.
	PCMLinear Encoding = "LINEAR_PCM"
	FLAC      Encoding = "FLAC"
	OGGOPUS   Encoding = "OGGOPUS"
	ALAW      Encoding = "ALAW"
	MULAW     Encoding = "MULAW"
)

// CanPlay reports whether an encoding's container is understood by the player.
// The PulseAudio/PipeWire CLI tools accept PCM/WAV only; compressed codecs need
// a general media player.
func (e Encoding) CanPlay(playerName string) bool {
	switch e {
	case PCMLinear:
		return true
	case FLAC, OGGOPUS, ALAW, MULAW:
		// paplay and pw-play hand the file to the sound server, which decodes
		// only PCM. ffplay, cvlc, aplay and sox's play handle these containers.
		switch playerName {
		case "ffplay", "cvlc", "aplay", "play":
			return true
		}
		return false
	}
	return false
}

// Player describes one CLI player: the binary name, its argv template for a
// file, and whether it can decode the encoding in use.
type Player struct {
	Name string
	// argv receives the audio file path and returns the full command.
	argv func(path string) []string
}

// Args builds the command line for playing path.
func (p Player) Args(path string) []string { return p.argv(path) }

// players lists candidates in preference order. paplay and pw-play come first
// because they are quiet on stderr and route through the user's own mixer;
// ffplay follows as the universal fallback that reads every container.
var players = []Player{
	{Name: "paplay", argv: func(p string) []string { return []string{"paplay", p} }},
	{Name: "pw-play", argv: func(p string) []string { return []string{"pw-play", p} }},
	{Name: "ffplay", argv: func(p string) []string {
		// -nodisp -autoexit keeps it headless; -loglevel quiet suppresses the
		// banner it prints on every run.
		return []string{"ffplay", "-nodisp", "-autoexit", "-loglevel", "quiet", p}
	}},
	{Name: "cvlc", argv: func(p string) []string {
		return []string{"cvlc", "--intf", "dummy", "--play-and-exit", "-q", p}
	}},
	{Name: "aplay", argv: func(p string) []string { return []string{"aplay", p} }},
	{Name: "play", argv: func(p string) []string { return []string{"play", p} }},
}

// ErrNoPlayer reports that no player can decode the requested encoding.
var ErrNoPlayer = errors.New("no audio player available")

// Find selects the player by name, or the first installed player that handles
// enc when name is empty. The returned error names what was tried.
func Find(name string, enc Encoding) (Player, []string, error) {
	tried := make([]string, 0, len(players))

	if name != "" {
		for _, p := range players {
			if p.Name == name {
				if _, err := exec.LookPath(name); err != nil {
					return Player{}, tried, fmt.Errorf("player %q not found on PATH", name)
				}
				if !enc.CanPlay(p.Name) {
					return Player{}, tried, fmt.Errorf("player %q cannot play %s", name, enc)
				}
				return p, tried, nil
			}
		}
		return Player{}, tried, fmt.Errorf("unknown player %q (available: %s)", name, listNames())
	}

	for _, p := range players {
		if _, err := exec.LookPath(p.Name); err != nil {
			continue
		}
		if !enc.CanPlay(p.Name) {
			tried = append(tried, p.Name)
			continue
		}
		return p, tried, nil
	}

	return Player{}, tried, fmt.Errorf("%w for %s (tried %s); install one of %s or pass --player",
		ErrNoPlayer, enc, strings.Join(tried, ", "), listNames())
}

// runner executes a command and returns its combined output. Tests replace it
// so no real player or audio device is needed.
var runner = func(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

// Play blocks until the player exits, returning its combined output on failure
// so the caller can surface why playback failed.
func Play(player Player, path string) error {
	args := player.Args(path)
	out, err := runner(args[0], args[1:]...)
	if err != nil {
		// Keep the first meaningful line; players write multi-line banners.
		detail := strings.TrimSpace(string(out))
		if detail != "" {
			for _, line := range strings.Split(detail, "\n") {
				if line = strings.TrimSpace(line); line != "" {
					detail = line
					break
				}
			}
		}
		return fmt.Errorf("%s: %w (%s)", player.Name, err, detail)
	}
	return nil
}

// Available returns the installed players that can handle enc, in preference
// order. Used for help text and error messages.
func Available(enc Encoding) []string {
	var out []string
	for _, p := range players {
		if _, err := exec.LookPath(p.Name); err != nil {
			continue
		}
		if !enc.CanPlay(p.Name) {
			continue
		}
		out = append(out, p.Name)
	}
	return out
}

func listNames() string {
	names := make([]string, len(players))
	for i, p := range players {
		names[i] = p.Name
	}
	return strings.Join(names, ", ")
}
