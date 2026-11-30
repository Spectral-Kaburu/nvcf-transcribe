// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package play

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// makeExecutable drops fake players on an ISOLATED PATH, so the real players
// installed on the machine cannot satisfy a lookup and mask the test's intent.
func makeExecutable(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// PATH is replaced, not appended: otherwise a real paplay/pw-play on the
	// machine is still found and the selection order under test is bypassed.
	t.Setenv("PATH", dir)
	return dir
}

func TestFindPrefersPulseAudioPipeWireOverFFplay(t *testing.T) {
	makeExecutable(t, "paplay", "pw-play", "ffplay", "aplay")

	p, _, err := Find("", PCMLinear)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if p.Name != "paplay" {
		t.Errorf("player = %q, want paplay", p.Name)
	}
}

func TestFindPicksFirstInstalled(t *testing.T) {
	makeExecutable(t, "ffplay", "aplay")

	p, _, err := Find("", PCMLinear)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if p.Name != "ffplay" {
		t.Errorf("player = %q, want ffplay", p.Name)
	}
}

// Compressed encodings must not be routed to the sound-server CLIs, which
// cannot decode them; the test installs only such players to prove selection
// fails rather than silently invoking something that cannot play the audio.
func TestFindSkipsPlayersThatCannotDecode(t *testing.T) {
	makeExecutable(t, "paplay", "pw-play")

	_, tried, err := Find("", OGGOPUS)
	if err == nil {
		t.Fatal("expected an error: paplay/pw-play cannot decode OGGOPUS")
	}
	if !errors.Is(err, ErrNoPlayer) {
		t.Errorf("err = %v, want ErrNoPlayer", err)
	}
	if len(tried) != 2 {
		t.Errorf("tried = %v, want the two sound-server tools", tried)
	}
}

func TestFindFindsGeneralPlayerForCompressed(t *testing.T) {
	makeExecutable(t, "paplay", "ffplay")

	p, _, err := Find("", FLAC)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if p.Name != "ffplay" {
		t.Errorf("player = %q, want ffplay", p.Name)
	}
}

func TestFindHonorsRequestedPlayer(t *testing.T) {
	makeExecutable(t, "paplay", "ffplay")

	p, _, err := Find("ffplay", PCMLinear)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if p.Name != "ffplay" {
		t.Errorf("player = %q, want ffplay", p.Name)
	}
}

func TestFindRejectsRequestedButUnsupported(t *testing.T) {
	makeExecutable(t, "paplay", "ffplay")

	// paplay exists but cannot decode OGGOPUS.
	if _, _, err := Find("paplay", OGGOPUS); err == nil {
		t.Error("expected an error when the requested player cannot decode the encoding")
	}
	// ffplay is not installed here.
	if _, _, err := Find("cvlc", PCMLinear); err == nil {
		t.Error("expected an error when the requested player is missing")
	}
}

func TestPlayBuildsCorrectArgv(t *testing.T) {
	var gotName string
	var gotArgs []string
	orig := runner
	runner = func(name string, args ...string) ([]byte, error) {
		gotName, gotArgs = name, args
		return nil, nil
	}
	t.Cleanup(func() { runner = orig })

	if err := Play(Player{Name: "paplay", argv: func(p string) []string { return []string{"paplay", p} }}, "/tmp/a.wav"); err != nil {
		t.Fatalf("Play: %v", err)
	}
	if gotName != "paplay" || len(gotArgs) != 1 || gotArgs[0] != "/tmp/a.wav" {
		t.Errorf("invoked %s %v, want paplay [/tmp/a.wav]", gotName, gotArgs)
	}

	if err := Play(players[2], "/tmp/a.wav"); err != nil {
		t.Fatalf("Play ffplay: %v", err)
	}
	if gotName != "ffplay" {
		t.Errorf("name = %q, want ffplay", gotName)
	}
	// -loglevel quiet must be present or ffplay writes a banner every run.
	joined := strings.Join(gotArgs, " ")
	if !strings.Contains(joined, "-nodisp") || !strings.Contains(joined, "-autoexit") || !strings.Contains(joined, "-loglevel quiet") {
		t.Errorf("ffplay args = %q, want headless quiet flags", joined)
	}
}

func TestPlaySurfacesFailure(t *testing.T) {
	orig := runner
	runner = func(string, ...string) ([]byte, error) {
		return []byte("paplay: Connection failed\nsecond line\n"), errors.New("exit status 1")
	}
	t.Cleanup(func() { runner = orig })

	err := Play(players[0], "/tmp/a.wav")
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "paplay: Connection failed") {
		t.Errorf("error should carry the first output line, got: %v", err)
	}
	if strings.Contains(err.Error(), "second line") {
		t.Errorf("error should not carry every line, got: %v", err)
	}
}

func TestAvailableListsRunnablePlayers(t *testing.T) {
	makeExecutable(t, "paplay", "ffplay", "cvlc")

	got := Available(PCMLinear)
	if len(got) != 3 || got[0] != "paplay" || got[1] != "ffplay" || got[2] != "cvlc" {
		t.Errorf("Available = %v, want [paplay ffplay cvlc]", got)
	}
	if l := len(Available(OGGOPUS)); l != 2 {
		t.Errorf("Available(OGGOPUS) = %d players, want 2 (paplay excluded)", l)
	}
}

// Guard against the encoding-name typo that would silently disable playback.
func TestEncodingNamesMatchCLIValues(t *testing.T) {
	for _, tc := range []struct {
		enc  Encoding
		want string
	}{
		{PCMLinear, "LINEAR_PCM"}, {FLAC, "FLAC"}, {OGGOPUS, "OGGOPUS"}, {ALAW, "ALAW"}, {MULAW, "MULAW"},
	} {
		if string(tc.enc) != tc.want {
			t.Errorf("encoding constant = %q, want %q", tc.enc, tc.want)
		}
	}
}

var _ = filepath.Join
