// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	grpccodes "google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	"nvcf-transcribe/internal/audio"
	"nvcf-transcribe/internal/config"
	"nvcf-transcribe/internal/play"
	"nvcf-transcribe/internal/riva"
	"nvcf-transcribe/internal/ui"
)

const version = "1.0.0"

const (
	exitOK       = 0
	exitError    = 1
	exitBadInput = 2
	exitUnavail  = 3
	exitRejected = 4
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	o, err := parseArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "speak: %v\n", err)
		return exitBadInput
	}

	if o.EnvFile != "" {
		config.LoadDotEnv(filepath.Dir(o.EnvFile))
	} else {
		exe, _ := os.Executable()
		config.LoadDotEnv(filepath.Dir(exe))
	}
	// Re-resolve after .env loading so a .env file can supply credentials,
	// server, language and voice. Explicit flags and the shell always win.
	if o.FunctionID == "" {
		o.FunctionID = config.FunctionID(config.ScopeTTS)
	}
	if o.APIKey == "" {
		o.APIKey = config.APIKey()
	}
	if o.Server == defServer {
		if v := config.Server(defServer); v != defServer {
			o.Server = v
		}
	}
	if o.LanguageCode == defLanguage {
		if v := config.Language(config.ScopeTTS, defLanguage); v != defLanguage {
			o.LanguageCode = v
		}
	}
	if o.VoiceName == "" {
		o.VoiceName = config.Voice()
	}

	if o.Help {
		printHelp()
		return exitOK
	}
	if o.Version {
		fmt.Printf("speak %s (riva-tts nvcf)\n", version)
		return exitOK
	}

	if o.NoColor {
		os.Setenv("NO_COLOR", "1")
	}

	if err := o.validate(); err != nil {
		fmt.Fprintf(os.Stderr, "speak: %v\n", err)
		return exitBadInput
	}

	conn, err := riva.Dial(riva.Config{
		Server:      o.Server,
		APIKey:      o.APIKey,
		FunctionID:  o.FunctionID,
		UseSSL:      !o.Insecure,
		Plaintext:   o.Plaintext,
		MaxMsgBytes: o.MaxMsgLen,
		Timeout:     time.Duration(o.TimeoutSec) * time.Second,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "speak: %v\n", err)
		return exitUnavail
	}
	defer conn.Close()

	if o.ListVoices {
		return listVoices(conn)
	}

	return synthesize(o, conn)
}

// listVoices prints the endpoint's voices in talk.py's --list-voices JSON shape:
// an object of language code -> {"voices": [...]}, sorted by language.
func listVoices(conn *riva.Connection) int {
	voices, err := conn.TTS().ListVoices(context.Background())
	if err != nil {
		return reportError(err)
	}

	langs := make([]string, 0, len(voices))
	for l := range voices {
		langs = append(langs, l)
	}
	sortStrings(langs)

	out := map[string]struct {
		Voices []string `json:"voices"`
	}{}
	for _, l := range langs {
		out[l] = struct {
			Voices []string `json:"voices"`
		}{Voices: voices[l]}
	}
	// Re-encode through a map so json.Marshal sorts keys, matching talk.py's
	// json.dumps(..., indent=4). Empty output prints "{}" like talk.py.
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "    ")
	if err := enc.Encode(out); err != nil {
		fmt.Fprintf(os.Stderr, "speak: %v\n", err)
		return exitError
	}
	return exitOK
}

// synthesize runs one synthesis and writes the audio wherever the user asked.
func synthesize(o *Options, conn *riva.Connection) int {
	req := buildRequest(o)

	// Audio is accumulated first: the response carries a single payload for the
	// unary call, and writing as we go for the stream needs buffering anyway
	// because the WAV header precedes the data.
	var pcm []byte
	var chunks [][]byte
	var words []riva.TTSWord
	var processed string

	// One clock across both paths: the summary reports what the user actually
	// waited for, synthesis plus the round trip.
	start := time.Now()
	if o.Stream {
		// talk.py streams until the response ends, reporting time to first
		// audio; word timings arrive on a metadata-only chunk with no audio.
		var startReported bool
		err := conn.TTS().SynthesizeOnline(context.Background(), req, func(r riva.SynthResult) error {
			if !startReported && len(r.Audio) > 0 {
				if !o.Quiet {
					fmt.Fprintf(os.Stderr, "Time to first audio: %.3fs\n", time.Since(start).Seconds())
				}
				startReported = true
			}
			words = append(words, r.Words...)
			if r.ProcessedTxt != "" {
				processed = r.ProcessedTxt
			}
			chunks = append(chunks, r.Audio)
			return nil
		})
		if err != nil {
			return reportError(err)
		}
		if !o.Quiet {
			fmt.Fprintf(os.Stderr, "Time spent: %.3fs\n", time.Since(start).Seconds())
		}
		pcm = appendBytes(chunks...)
	} else {
		res, err := conn.TTS().Synthesize(context.Background(), req)
		if err != nil {
			return reportError(err)
		}
		pcm = res.Audio
		words = res.Words
		processed = res.ProcessedTxt
	}

	if len(pcm) == 0 {
		fmt.Fprintln(os.Stderr, "speak: synthesis returned no audio")
		return exitError
	}

	// --stdout pipes the audio out, which is a different destination than a
	// speaker: nothing is saved and nothing is played.
	if o.RawStdout {
		writeStdout(o, pcm)
		if o.WordOffsets {
			printWordTimings(words)
		}
		return exitOK
	}

	// The file is written only where the user asked for it; otherwise the
	// synthesized audio is discarded after playback.
	if o.Output != "" {
		if err := writeAudio(o, o.Output, pcm); err != nil {
			fmt.Fprintf(os.Stderr, "speak: %v\n", err)
			return exitError
		}
		reportSuccess(o, o.Output, pcm)
	}

	printWordTimings(words)
	if processed != "" && processed != o.Text {
		fmt.Fprintf(os.Stderr, "processed: %s\n", processed)
	}

	// Autoplay is the default action: the audio is meant to be heard. A temp
	// file is staged so a CLI player has something to read, then removed.
	code := exitOK
	if o.Play {
		code = playFetchedAudio(o, pcm)
	}

	// The summary is the last thing on stderr so it reflects the whole wait,
	// playback included. Colors follow the thresholds, and degrade to plain
	// text when stderr is not a terminal or NO_COLOR is set.
	elapsed := time.Since(start)
	if !o.Quiet {
		printTimingSummary(elapsed)
	}
	if o.JSON {
		printJSONResult(o, elapsed, code)
	}
	return code
}

// timing thresholds for the summary line.
const (
	// under this the round trip felt instant
	fastThreshold = 5 * time.Second
	// at or above this the user had time to wonder
	slowThreshold = 25 * time.Second
)

// printTimingSummary writes the one-line elapsed summary to stderr, colored by
// how long the wait was. The theme is rebuilt per render rather than cached:
// NO_COLOR and the terminal check both depend on state that can change between
// runs.
func printTimingSummary(d time.Duration) {
	secs := d.Seconds()
	theme := ui.NewStderrTheme(ui.DefaultPalette())
	var line string
	switch {
	case secs >= slowThreshold.Seconds():
		line = theme.Err.Render(fmt.Sprintf("✗ slow: done in %.2fs", secs))
	case secs >= fastThreshold.Seconds():
		line = theme.Warn.Render(fmt.Sprintf("! done in %.2fs", secs))
	default:
		line = theme.OK.Render(fmt.Sprintf("✓ done in %.2fs", secs))
	}
	fmt.Fprintln(os.Stderr, line)
}

// jsonResult is the machine-readable shape of a completed speak run.
type jsonResult struct {
	OK             bool    `json:"ok"`
	ElapsedSeconds float64 `json:"elapsed_seconds"`
	// File is the saved audio path, or null when nothing was saved.
	File *string `json:"file"`
}

// printJSONResult writes one JSON object to stdout. It goes to stdout, not
// stderr, so callers can consume it while reading the human line separately;
// --stdout already claimed stdout for audio, so the two are rejected in validate.
func printJSONResult(o *Options, d time.Duration, code int) {
	res := jsonResult{
		OK:             code == exitOK,
		ElapsedSeconds: round2(d.Seconds()),
	}
	if o.Output != "" {
		f := o.Output
		res.File = &f
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "    ")
	if err := enc.Encode(res); err != nil {
		fmt.Fprintf(os.Stderr, "speak: %v\n", err)
	}
}

// round2 keeps the JSON number short without float formatting surprises.
func round2(f float64) float64 {
	return float64(int64(f*100+0.5)) / 100
}

// playFetchedAudio stages the audio as a playable file and invokes the player.
// The other applications' audio is ducked here rather than at request time, so
// it is lowered for exactly the duration of the playback and not a moment
// before. The player must run before ducking is undone, otherwise a failed
// player leaves the mixer ducked for the whole run.
func playFetchedAudio(o *Options, pcm []byte) int {
	tmp, cleanup, err := stageForPlayback(o, pcm)
	if err != nil {
		fmt.Fprintf(os.Stderr, "speak: %v\n", err)
		return exitError
	}
	defer cleanup()

	if o.Duck {
		// Ducking failure is never fatal: playback proceeds un-accompanied.
		d := audio.New(audio.BackendAuto, o.DuckLevel)
		if err := d.Duck(); err != nil {
			fmt.Fprintf(os.Stderr, "speak: warning: ducking disabled: %v\n", err)
		} else {
			// defer runs after the player exits, so the restore lands
			// immediately after the last sample.
			defer d.Restore()
		}
	}

	if err := playAudio(o, tmp, o.PlaybackSpeed); err != nil {
		fmt.Fprintf(os.Stderr, "speak: %v\n", err)
		return exitError
	}
	return exitOK
}

// writeStdout writes the audio to stdout: a WAV header for LINEAR_PCM, raw
// bytes for the compressed containers.
func writeStdout(o *Options, pcm []byte) {
	if o.wavOnly() {
		if err := audio.WriteWAV("/dev/stdout", audio.WAVHeader{
			SampleRate:    uint32(o.SampleRate),
			Channels:      1,
			BitsPerSample: bitsFor(o.Encoding),
		}, pcm); err != nil {
			fmt.Fprintf(os.Stderr, "speak: %v\n", err)
		}
		return
	}
	if _, err := os.Stdout.Write(pcm); err != nil {
		fmt.Fprintf(os.Stderr, "speak: %v\n", err)
	}
}

func printWordTimings(words []riva.TTSWord) {
	// talk.py prints one line per word in this exact form.
	for _, w := range words {
		fmt.Fprintf(os.Stderr, "word: %q start: %d ms end: %d ms\n", w.Word, w.StartMS, w.EndMS)
	}
}

// stageForPlayback writes pcm to a temp file a CLI player can read, returning
// the path and a cleanup func. The header mirrors the request, so the audio
// plays at the rate it was synthesized at.
func stageForPlayback(o *Options, pcm []byte) (string, func(), error) {
	f, err := os.CreateTemp("", "speak-*.wav")
	if err != nil {
		return "", nil, err
	}
	path := f.Name()
	cleanup := func() { os.Remove(path) }
	if err := f.Close(); err != nil {
		cleanup()
		return "", nil, err
	}
	if err := audio.WriteWAV(path, audio.WAVHeader{
		SampleRate:    uint32(o.SampleRate),
		Channels:      1,
		BitsPerSample: bitsFor(o.Encoding),
	}, pcm); err != nil {
		cleanup()
		return "", nil, err
	}
	return path, cleanup, nil
}

// playAudio invokes the selected CLI player on path. It is an error when no
// player can handle the encoding, because autoplay is the default action and
// silently skipping it would hide the audio.
func playAudio(o *Options, path string, speed float64) error {
	player, _, err := play.Find(o.Player, play.Encoding(o.Encoding), speed)
	if err != nil {
		return fmt.Errorf("cannot play %s: %w", path, err)
	}
	// Warn if speed adjustment requested but player doesn't support it
	if speed != 1.0 && player.Name != "ffplay" && player.Name != "cvlc" {
		fmt.Fprintf(os.Stderr, "speak: warning: player %q does not support playback speed; playing at normal speed\n", player.Name)
		speed = 1.0
	}
	if err := play.Play(player, path, speed); err != nil {
		return fmt.Errorf("playback failed: %w", err)
	}
	return nil
}

// writeAudio writes pcm to path, adding a WAV header for LINEAR_PCM and writing
// the compressed containers verbatim.
func writeAudio(o *Options, path string, pcm []byte) error {
	if !o.wavOnly() {
		return os.WriteFile(path, pcm, 0o644)
	}
	return audio.WriteWAV(path, audio.WAVHeader{
		SampleRate:    uint32(o.SampleRate),
		Channels:      1,
		BitsPerSample: bitsFor(o.Encoding),
	}, pcm)
}

func buildRequest(o *Options) riva.TTSRequest {
	return riva.TTSRequest{
		Text:               o.Text,
		LanguageCode:       o.LanguageCode,
		VoiceName:          o.VoiceName,
		Encoding:           encodingFor(o.Encoding),
		SampleRate:         int32(o.SampleRate),
		WordTimeOffsets:    o.WordOffsets,
		CustomDictionary:   o.CustomDictionary,
		CustomConfig:       o.CustomConfig,
		ZeroShotPromptPath: o.PromptFile,
		PromptEncoding:     encodingFor(orDefault(o.PromptEncoding, "LINEAR_PCM")),
		ZeroShotQuality:    int32(o.PromptQuality),
		ZeroShotTranscript: o.PromptText,
	}
}

// writeFile writes data to path with standard permissions.
func writeFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0o644)
}

func reportSuccess(o *Options, dest string, pcm []byte) {
	if o.Quiet {
		return
	}
	dur := float64(len(pcm)) / (float64(o.SampleRate) * float64(bitsFor(o.Encoding)) / 8)
	fmt.Fprintf(os.Stderr, "✓ %s  %.2fs (%d bytes)  %s\n", dest, dur, len(pcm), o.VoiceLabel())
}

func (o *Options) VoiceLabel() string {
	if o.VoiceName != "" {
		return "voice " + o.VoiceName
	}
	return "voice (default for " + o.LanguageCode + ")"
}

func reportError(err error) int {
	cause := err
	for {
		u := unwrap(cause)
		if u == nil {
			break
		}
		cause = u
	}
	st, ok := grpcstatus.FromError(cause)
	if ok {
		reportStatus(st)
		return exitCodeFor(st.Code())
	}
	fmt.Fprintf(os.Stderr, "speak: %v\n", err)
	return exitError
}

func reportStatus(st *grpcstatus.Status) {
	detail := strings.TrimSpace(causeMessage(st.Err()))
	if detail == "" {
		detail = st.Code().String()
	}
	switch st.Code() {
	case grpccodes.Unavailable, grpccodes.DeadlineExceeded:
		fmt.Fprintf(os.Stderr, "speak: endpoint unreachable: %s\n", detail)
	case grpccodes.InvalidArgument, grpccodes.NotFound:
		fmt.Fprintf(os.Stderr, "speak: request rejected: %s\n", detail)
	default:
		fmt.Fprintf(os.Stderr, "speak: failed (%s): %s\n", st.Code(), detail)
	}
}

func exitCodeFor(c grpccodes.Code) int {
	switch c {
	case grpccodes.Unavailable, grpccodes.DeadlineExceeded:
		return exitUnavail
	case grpccodes.InvalidArgument, grpccodes.NotFound:
		return exitRejected
	default:
		return exitError
	}
}

func causeMessage(err error) string {
	msg := err.Error()
	if i := strings.Index(msg, "desc = "); i >= 0 {
		return msg[i+len("desc = "):]
	}
	return msg
}

func unwrap(err error) error {
	u, ok := err.(interface{ Unwrap() error })
	if !ok {
		return nil
	}
	return u.Unwrap()
}

// --- small helpers, kept local so the CLI has no utils package ---

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func appendBytes(parts ...[]byte) []byte {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 0, n)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// encodingFor maps the flag spelling to the proto enum. Riva treats an
// unspecified encoding as an error for TTS, so an unknown name maps to PCM
// rather than UNSPECIFIED.
func encodingFor(name string) riva.AudioEncoding {
	switch name {
	case "FLAC":
		return riva.AudioEncoding_FLAC
	case "OGGOPUS":
		return riva.AudioEncoding_OGGOPUS
	case "ALAW":
		return riva.AudioEncoding_ALAW
	case "MULAW":
		return riva.AudioEncoding_MULAW
	default:
		return riva.AudioEncoding_LINEAR_PCM
	}
}

// bitsFor returns the PCM sample width the server emits. Riva returns 16-bit
// samples for LINEAR_PCM; the compressed encodings wrap 16-bit audio, so the
// same depth applies after decoding.
func bitsFor(name string) uint16 {
	if name == "OGGOPUS" {
		return 16
	}
	return 16
}

// wavOnly reports whether the output can be wrapped in a WAV header. Non-PCM
// encodings are container/codec streams; writing them inside a WAVE data chunk
// would produce a file no player recognizes.
func (o *Options) wavOnly() bool { return o.Encoding == "LINEAR_PCM" }
