// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package testkit

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"nvcf-transcribe/internal/audio"
	"nvcf-transcribe/internal/riva"
)

// buildSpeak compiles cmd/speak into a temp dir and returns its path. Building
// the real binary (rather than calling the package) means this exercises the
// shipped artifact: flag parsing, .env loading, output writing, exit codes.
func buildSpeak(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "speak")
	cmd := exec.Command("go", "build", "-o", bin, "../cmd/speak")
	cmd.Dir = "."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build speak: %v\n%s", err, out)
	}
	return bin
}

// runSpeak invokes the binary with env pointing at the local server.
func runSpeak(t *testing.T, bin, addr, dir string, args ...string) (string, string, int) {
	t.Helper()
	// The local server speaks plaintext h2c, so the client must be told not to
	// attempt a TLS handshake. Prepended before exec.Command captures them.
	args = append([]string{"--plaintext"}, args...)
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"NVCF_TTS_FUNCTION_ID=local-test-fid",
		"NVCF_API_KEY=nvapi-local-test-key",
		"NVCF_SERVER="+addr,
		"NO_COLOR=1",
	)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("run speak: %v", err)
	}
	return stdout.String(), stderr.String(), code
}

// TestSpeakSynthesizesWAVOverRealGRPC runs the binary against the local Riva
// server and asserts the audio landed in a playable WAV. This covers the path
// the NVCF endpoint is unreachable for: request construction, metadata, the
// unary RPC, and WAV writing.
func TestSpeakSynthesizesWAVOverRealGRPC(t *testing.T) {
	srv := &TTSServer{
		SynthWords: []*riva.WordTiming{{Word: "test", StartTime: 0, EndTime: 2500}},
	}
	addr, stop, err := StartTTSServer(srv)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	speak := buildSpeak(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "out.wav")

	_, stderr, code := runSpeak(t, speak, addr, dir,
		"--voice", "Chatterbox-Multilingual.en-US.Male",
		"--text", "this audio is generated from nvidia's text to speech model",
		"--word-time-offsets",
		"--output", out)
	if code != exitOK {
		t.Fatalf("exit code = %d, want 0\nstderr:\n%s", code, stderr)
	}

	// The request must carry what talk.py sends.
	if len(srv.Requests) != 1 {
		t.Fatalf("server saw %d requests, want 1", len(srv.Requests))
	}
	req := srv.Requests[0]
	if got := req.GetText(); got != "this audio is generated from nvidia's text to speech model" {
		t.Errorf("text = %q", got)
	}
	if got := req.GetVoiceName(); got != "Chatterbox-Multilingual.en-US.Male" {
		t.Errorf("voice = %q", got)
	}
	if got := req.GetLanguageCode(); got != "en-US" {
		t.Errorf("language = %q", got)
	}
	if req.GetSampleRateHz() != 22050 {
		t.Errorf("sample rate = %d, want 22050", req.GetSampleRateHz())
	}
	if !req.GetEnableWordTimeOffsets() {
		t.Error("word time offsets not requested")
	}

	// The WAV must parse back with the requested geometry and payload.
	w, err := audio.Parse(out)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if w.SampleRate() != 22050 || w.Channels() != 1 {
		t.Errorf("wav geometry: rate=%d ch=%d", w.SampleRate(), w.Channels())
	}
	wantSamples := 22050 / 4 // 0.25 s
	if got := len(w.Data()) / 2; got != wantSamples {
		t.Errorf("samples = %d, want %d", got, wantSamples)
	}

	// Word timings must be reported in talk.py's format.
	if want := `word: "test" start: 0 ms end: 2500 ms`; !strings.Contains(stderr, want) {
		t.Errorf("stderr missing %q, got:\n%s", want, stderr)
	}
}

// TestSpeakStreamingAssemblesOrderedChunks verifies the stream path reassembles
// audio in order, since chunks are sized to expose an ordering bug.
func TestSpeakStreamingAssemblesOrderedChunks(t *testing.T) {
	srv := &TTSServer{}
	addr, stop, err := StartTTSServer(srv)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	speak := buildSpeak(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "stream.wav")

	_, stderr, code := runSpeak(t, speak, addr, dir,
		"--stream", "--voice", "Chatterbox-Multilingual.en-US.Male",
		"--text", "streaming path", "--output", out)
	if code != exitOK {
		t.Fatalf("exit code = %d, want 0\nstderr:\n%s", code, stderr)
	}

	w, err := audio.Parse(out)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	// 0.75s at 22050 Hz.
	wantSamples := 22050 * 3 / 4
	if got := len(w.Data()) / 2; got != wantSamples {
		t.Errorf("streamed samples = %d, want %d", got, wantSamples)
	}
	// The sine the server emits is 440 Hz; comparing the assembled bytes to a
	// fresh 0.75s tone proves chunks were concatenated in order, since any
	// reordering would put a different phase at each offset.
	if want := toneBytes(22050, 0.75); !bytes.Equal(w.Data(), want) {
		t.Error("assembled audio is not the ordered concatenation of the server's chunks")
	}
	if !strings.Contains(stderr, "Time to first audio") {
		t.Error("missing time-to-first-audio line")
	}
}

// toneBytes is a local copy of the server's sine generator, used as the
// expected stream output.
func toneBytes(rate int32, dur float64) []byte {
	n := int(float64(rate) * dur)
	out := make([]byte, n*2)
	for i := range n {
		v := int16(8000 * math.Sin(2*math.Pi*440*float64(i)/float64(rate)))
		out[2*i], out[2*i+1] = byte(v), byte(uint16(v)>>8)
	}
	return out
}

// TestSpeakListVoicesMatchesTalkPyJSON checks the JSON shape talk.py emits,
// since pipelines parse it.
func TestSpeakListVoicesMatchesTalkPyJSON(t *testing.T) {
	srv := &TTSServer{}
	addr, stop, err := StartTTSServer(srv)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	speak := buildSpeak(t)
	dir := t.TempDir()

	stdout, stderr, code := runSpeak(t, speak, addr, dir, "--list-voices")
	if code != exitOK {
		t.Fatalf("exit code = %d, want 0\nstderr:\n%s", code, stderr)
	}

	var got map[string]struct {
		Voices []string `json:"voices"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("output is not the documented JSON: %v\n%s", err, stdout)
	}
	want := []string{"Chatterbox-Multilingual.en-US.Male", "Chatterbox-Multilingual.en-US.Female"}
	if v, ok := got["en-US"]; !ok || len(v.Voices) != 2 || v.Voices[0] != want[0] || v.Voices[1] != want[1] {
		t.Errorf("en-US voices = %v, want %v", v.Voices, want)
	}
}

// TestSpeakExitCodes covers the documented exit-code contract over real gRPC
// errors, which is what callers script against.
func TestSpeakExitCodes(t *testing.T) {
	srv := &TTSServer{}
	addr, stop, err := StartTTSServer(srv)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	speak := buildSpeak(t)
	dir := t.TempDir()

	cases := []struct {
		name string
		args []string
		want int
	}{
		{"success", []string{"--voice", "Chatterbox-Multilingual.en-US.Male", "--text", "hi"}, 0},
		{"rejected voice", []string{"--text", "hi"}, exitRejected},
		{"bad input: no text", nil, exitBadInput},
		{"bad input: unknown flag", []string{"--bogus", "x"}, exitBadInput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, stderr, code := runSpeak(t, speak, addr, dir, tc.args...)
			if code != tc.want {
				t.Errorf("exit code = %d, want %d\nstderr:\n%s", code, tc.want, stderr)
			}
		})
	}
}

// TestSpeakAutoplaysByDefault verifies the new default: audio is played with no
// --play flag, and the file is not written unless --output is given.
func TestSpeakAutoplaysByDefault(t *testing.T) {
	srv := &TTSServer{}
	addr, stop, err := StartTTSServer(srv)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	// A player that records the path it was handed, so the temp file used for
	// playback can be inspected as it played. The script's shebang uses an
	// absolute sh path because PATH is replaced with playerDir, hiding /bin/sh.
	playerDir := t.TempDir()
	marker := filepath.Join(playerDir, "invoked")
	shPath, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	script := "#!" + shPath + "\ncp \"$*\" " + marker + ".play\nexit 0\n"
	if err := os.WriteFile(filepath.Join(playerDir, "paplay"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	speak := buildSpeak(t)
	dir := t.TempDir()

	// No --play, no --output: audio must still be played.
	cmd := exec.Command(speak, "--plaintext",
		"--voice", "Chatterbox-Multilingual.en-US.Male",
		"--text", "play me", "--player", "paplay")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"NVCF_TTS_FUNCTION_ID=local-test-fid",
		"NVCF_API_KEY=nvapi-local-test-key",
		"NVCF_SERVER="+addr,
		"NO_COLOR=1",
		// playerDir first so the fake paplay wins, but the system dirs stay so
		// the script's cp/sh resolve.
		"PATH="+playerDir+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("run: %v\nstderr:\n%s", err, stderr.String())
	}

	// The player must have been invoked with real audio.
	playCopy, err := os.Open(marker + ".play")
	if err != nil {
		t.Fatalf("no player invoked, or no audio handed over: %v\nstderr:\n%s", err, stderr.String())
	}
	defer playCopy.Close()
	w, err := audio.Parse(marker + ".play")
	if err != nil {
		t.Fatalf("played file is not a valid WAV: %v", err)
	}
	if got := len(w.Data()) / 2; got != 22050/4 {
		t.Errorf("played samples = %d, want %d", got, 22050/4)
	}

	// Nothing must be saved when --output is absent.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("files written without --output: %v", entries)
	}
}

// TestSpeakSavesOnlyWhenAsked verifies the file is written on --output and the
// audio still plays, and that --no-play saves without playing.
func TestSpeakSavesOnlyWhenAsked(t *testing.T) {
	srv := &TTSServer{}
	addr, stop, err := StartTTSServer(srv)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	playerDir := t.TempDir()
	marker := filepath.Join(playerDir, "invoked")
	shPath, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	script := "#!" + shPath + "\ntouch " + marker + "\nexit 0\n"
	if err := os.WriteFile(filepath.Join(playerDir, "paplay"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	speak := buildSpeak(t)
	dir := t.TempDir()
	saved := filepath.Join(dir, "saved.wav")

	// With --output: file written AND played (default play is on).
	cmd := exec.Command(speak, "--plaintext",
		"--voice", "Chatterbox-Multilingual.en-US.Male",
		"--text", "save me", "--output", saved, "--player", "paplay")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"NVCF_TTS_FUNCTION_ID=local-test-fid",
		"NVCF_API_KEY=nvapi-local-test-key",
		"NVCF_SERVER="+addr,
		"NO_COLOR=1",
		"PATH="+playerDir+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("run: %v\nstderr:\n%s", err, stderr.String())
	}
	if _, err := os.Stat(saved); err != nil {
		t.Errorf("--output did not produce %s: %v", saved, err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("player not invoked when --output was given: %v", err)
	}

	// With --no-play: file written, player NOT invoked.
	if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	cmd = exec.Command(speak, "--plaintext",
		"--voice", "Chatterbox-Multilingual.en-US.Male",
		"--text", "save me only", "--output", saved, "--no-play", "--player", "paplay")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"NVCF_TTS_FUNCTION_ID=local-test-fid",
		"NVCF_API_KEY=nvapi-local-test-key",
		"NVCF_SERVER="+addr,
		"NO_COLOR=1",
		"PATH="+playerDir+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("run: %v\nstderr:\n%s", err, stderr.String())
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("player invoked despite --no-play")
	}
	if !stderr_Contains(stderr.String(), saved) {
		t.Errorf("no confirmation line for %s, got: %s", saved, stderr.String())
	}
}

func stderr_Contains(s, sub string) bool { return strings.Contains(s, sub) }

// Exit codes must match cmd/speak's values; asserted by TestSpeakExitCodes.
const (
	exitOK       = 0
	exitError    = 1
	exitBadInput = 2
	exitUnavail  = 3
	exitRejected = 4
)
