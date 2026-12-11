// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	"nvcf-transcribe/internal/audio"
	"nvcf-transcribe/internal/boost"
	"nvcf-transcribe/internal/config"
	"nvcf-transcribe/internal/riva"
	"nvcf-transcribe/internal/ui"
)

const version = "1.0.0"

// exit codes keep shell composition predictable, matching the Python client's
// documented set.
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
		fmt.Fprintf(os.Stderr, "transcribe: %v\n", err)
		return exitBadInput
	}

	if o.EnvFile != "" {
		config.LoadDotEnv(filepath.Dir(o.EnvFile))
	} else {
		exe, _ := os.Executable()
		config.LoadDotEnv(filepath.Dir(exe))
	}
	// Re-read flag defaults that may have come from .env files now loaded.
	o.applyEnvDefaults()

	if o.Help {
		printHelpScreen()
		return exitOK
	}
	if o.Version {
		fmt.Printf("transcribe %s (riva-asr nvcf)\n", version)
		return exitOK
	}

	if o.NoColor {
		os.Setenv("NO_COLOR", "1")
	}
	theme := ui.NewTheme(ui.DefaultPalette())

	boostPath, err := boost.DefaultPath()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", theme.Err.Render("error:"), err)
		return exitBadInput
	}
	if err := o.applyPersistentBoost(boostPath); err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", theme.Err.Render("error:"), err)
		return exitBadInput
	}

	if err := o.validate(); err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", theme.Err.Render("error:"), err)
		return exitBadInput
	}

	wavs, code := loadAudio(o, theme)
	if code != exitOK {
		return code
	}

	conn, err := riva.Dial(riva.Config{
		Server:        o.Server,
		APIKey:        o.APIKey,
		FunctionID:    o.FunctionID,
		UseSSL:        !o.Insecure,
		Plaintext:     o.Plaintext,
		MaxMsgBytes:   o.MaxMsgLen,
		ExtraMetadata: nil,
		Timeout:       time.Duration(o.TimeoutSec) * time.Second,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v (server: %s)\n", theme.Err.Render("error:"), err, o.Server)
		return exitUnavail
	}
	defer conn.Close()
	client := conn.ASR()

	worst := exitOK
	for i, w := range wavs {
		if !o.Quiet {
			printFileHeader(theme, o.InputFiles[i], w, len(wavs) > 1)
		}
		code := transcribeOne(o, theme, client, w, o.InputFiles[i])
		if code == exitOK {
			continue
		}
		worst = code
		// Endpoint trouble is global; stop hammering a dead server and report
		// the per-file results already produced.
		if code == exitUnavail {
			return code
		}
	}

	return worst
}

// applyEnvDefaults re-resolves environment values after .env loading, so a
// .env file can supply Server, LanguageCode, FunctionID and APIKey. Values
// already set by explicit flags or the shell are never overwritten.
func (o *Options) applyEnvDefaults() {
	if o.FunctionID == "" {
		o.FunctionID = config.FunctionID(config.ScopeASR)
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
		if v := config.Language(config.ScopeASR, defLanguage); v != defLanguage {
			o.LanguageCode = v
		}
	}
}

func printHelpScreen() {
	theme := ui.NewTheme(ui.DefaultPalette())
	renderHelp(theme)
}

// loadAudio reads every input path, validating existence and format up front so
// a batch reports all bad inputs before any billable request is sent.
func loadAudio(o *Options, t *ui.Theme) ([]*audio.WAV, int) {
	out := make([]*audio.WAV, 0, len(o.InputFiles))
	for _, path := range o.InputFiles {
		info, err := os.Stat(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s %v\n", t.Err.Render("error:"), err)
			return nil, exitBadInput
		}
		if info.IsDir() {
			fmt.Fprintf(os.Stderr, "%s is a directory, expected a WAV file: %s\n", t.Err.Render("error:"), path)
			return nil, exitBadInput
		}
		if o.Raw {
			// Raw mode: send bytes as-is; build a minimal descriptor so the
			// request can still carry format hints from flags.
			data, err := os.ReadFile(path)
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s %v\n", t.Err.Render("error:"), err)
				return nil, exitBadInput
			}
			raw := audio.Raw{Data: data, Rate: 16000, Channels: 1}.AsWAV()
			out = append(out, &raw)
			continue
		}
		w, err := audio.Parse(path)
		if err != nil {
			if errors.Is(err, audio.ErrNotWAV) {
				fmt.Fprintf(os.Stderr, "%s %s is not a RIFF/WAVE file (use --raw to send it verbatim)\n",
					t.Err.Render("error:"), path)
				return nil, exitBadInput
			}
			fmt.Fprintf(os.Stderr, "%s %v\n", t.Err.Render("error:"), err)
			return nil, exitBadInput
		}
		if err := w.ValidateForASR(); err != nil {
			fmt.Fprintf(os.Stderr, "%s %s: %v\n", t.Err.Render("error:"), path, err)
			return nil, exitBadInput
		}
		out = append(out, w)
	}
	return out, exitOK
}

func printFileHeader(t *ui.Theme, path string, w *audio.WAV, multi bool) {
	if multi {
		fmt.Println(t.Section.Render("▸ " + path))
	}
	name := t.Label.Render("file")
	info := []string{
		fmt.Sprintf("%s %s", name, t.Desc.Render(path)),
	}
	info = append(info,
		fmt.Sprintf("%s %s", t.Muted.Render("rate"), fmt.Sprintf("%d Hz", w.SampleRate())),
		fmt.Sprintf("%s %s", t.Muted.Render("channels"), fmt.Sprintf("%d", w.Channels())),
		fmt.Sprintf("%s %s", t.Muted.Render("duration"), fmt.Sprintf("%.2fs", w.Duration())),
	)
	fmt.Fprintln(os.Stderr, "  "+strings.Join(info, t.Muted.Render(" • ")))
}

// transcribeOne sends one request and prints results. Returns an exit code.
func transcribeOne(o *Options, t *ui.Theme, client *riva.ASRClient, w *audio.WAV, path string) int {
	req := buildRequest(o, w)

	ctx := context.Background()
	start := time.Now()
	res, err := client.Recognize(ctx, req)
	if err != nil {
		return reportRPCError(t, err, path, o.Server, start)
	}

	if o.JSON {
		printJSON(o, t, path, res, time.Since(start))
	} else {
		printTranscript(o, t, res, time.Since(start))
	}
	return exitOK
}

func buildRequest(o *Options, w *audio.WAV) riva.ASRRequest {
	return riva.ASRRequest{
		Audio:            w,
		LanguageCode:     o.LanguageCode,
		ModelName:        o.ModelName,
		MaxAlternatives:  int32(o.Alternatives),
		WordTimeOffsets:  o.WordTimeOffsets,
		Punctuation:      o.Punctuation,
		ProfanityFilter:  o.ProfanityFilter,
		Verbatim:         o.Verbatim,
		BoostedLMWords:   o.BoostedLMWords,
		BoostedLMScore:   o.BoostedLMScore,
		Diarization:      o.Diarization,
		DiarMaxSpeakers:  int32(o.DiarMaxSpeakers),
		StartHistory:     int32(o.StartHistory),
		StartThreshold:   o.StartThreshold,
		StopHistory:      int32(o.StopHistory),
		StopThreshold:    o.StopThreshold,
		StopHistoryEOU:   int32(o.StopHistoryEOU),
		StopThresholdEOU: o.StopThreshEOU,
		CustomConfig:     o.CustomConfig,
	}
}

// reportRPCError maps gRPC status codes to documented exit codes. The client
// wraps RPC errors with fmt.Errorf, so status.FromError is used on the
// unwrapped cause to keep the server's own message text.
func reportRPCError(t *ui.Theme, err error, path, server string, start time.Time) int {
	cause := err
	for {
		u := errors.Unwrap(cause)
		if u == nil {
			break
		}
		cause = u
	}
	if st, ok := grpcstatus.FromError(cause); ok {
		return reportStatus(t, st, path, start, server)
	}
	if st, ok := grpcstatus.FromError(err); ok {
		return reportStatus(t, st, path, start, server)
	}
	fmt.Fprintf(os.Stderr, "%s %s failed: %v\n", t.Err.Render("error:"), path, err)
	return exitError
}

func reportStatus(t *ui.Theme, st *grpcstatus.Status, path string, start time.Time, server string) int {
	// Detail is the server's own text; the wrapper prefix is dropped.
	detail := strings.TrimSpace(causeMessage(st.Err()))
	if detail == "" {
		detail = st.Code().String()
	}
	switch st.Code() {
	case codes.Unavailable, codes.DeadlineExceeded:
		fmt.Fprintf(os.Stderr, "%s cannot reach %s: %s\n",
			t.Err.Render("error:"), server, detail)
		return exitUnavail
	case codes.InvalidArgument, codes.NotFound:
		fmt.Fprintf(os.Stderr, "%s %s: %s\n", t.Err.Render("error:"), path, detail)
		return exitRejected
	default:
		fmt.Fprintf(os.Stderr, "%s %s failed (%s): %s\n",
			t.Err.Render("error:"), path, st.Code(), detail)
		return exitError
	}
}

// causeMessage extracts the "desc = ..." payload from a gRPC error string,
// dropping the "code = X" prefix.
func causeMessage(err error) string {
	msg := err.Error()
	if i := strings.Index(msg, "desc = "); i >= 0 {
		return msg[i+len("desc = "):]
	}
	if _, ok := grpcstatus.FromError(err); ok {
		return ""
	}
	return msg
}

func printTranscript(o *Options, t *ui.Theme, res *riva.RecognizeResult, elapsed time.Duration) {
	if o.Quiet {
		for _, r := range res.Results {
			fmt.Println(r.Transcript)
		}
		return
	}
	for _, r := range res.Results {
		fmt.Println(t.Panel.Render(r.Transcript))
		fmt.Println(t.Muted.Render(fmt.Sprintf("  Confidence: %9.4f", r.Confidence)))
		if o.WordTimeOffsets || o.Diarization {
			for _, w := range r.Words {
				line := fmt.Sprintf("  %7.2fs - %7.2fs  %s  confidence=%.4f", float64(w.StartTime)/1000, float64(w.EndTime)/1000, w.Word, w.Confidence)
				if o.Diarization {
					line = fmt.Sprintf("  speaker %-2d  ", w.SpeakerTag) + strings.TrimPrefix(line, "  ")
				}
				fmt.Println(t.Muted.Render(line))
			}
		}
	}
	fmt.Fprintln(os.Stderr, t.Muted.Render(fmt.Sprintf("  ✓ %.2fs audio in %.2fs", rivaSeconds(res), elapsed.Seconds())))
}

func rivaSeconds(res *riva.RecognizeResult) float64 {
	var s float64
	for _, r := range res.Results {
		if float64(r.AudioProcessed) > s {
			s = float64(r.AudioProcessed)
		}
	}
	return s
}

// jsonDoc is the --json output shape: stable field names for pipelines. Each
// element of "passages" is one SpeechRecognitionResult as the Riva endpoint
// splits long audio, mirroring the passages the prose view prints.
type jsonDoc struct {
	File       string        `json:"file"`
	ElapsedMS  int64         `json:"elapsed_ms"`
	Passages   []jsonPassage `json:"passages"`
	Transcript string        `json:"transcript"`
}

// jsonPassage is one recognized passage.
type jsonPassage struct {
	Transcript string     `json:"transcript"`
	Confidence float32    `json:"confidence"`
	Channel    int32      `json:"channel_tag"`
	AudioProc  float32    `json:"audio_processed"`
	Words      []jsonWord `json:"words,omitempty"`
}

type jsonWord struct {
	Word       string  `json:"word"`
	StartMS    int32   `json:"start_ms"`
	EndMS      int32   `json:"end_ms"`
	Confidence float32 `json:"confidence"`
	Speaker    int32   `json:"speaker_tag,omitempty"`
}

// printJSON emits passages. Words are included only when the run asked for them
// (--word-time-offsets or --diarization): the endpoint returns word timings
// whether or not they were requested, and including them unconditionally turns
// --json into a word dump that duplicates what the prose view shows.
func printJSON(o *Options, t *ui.Theme, path string, res *riva.RecognizeResult, elapsed time.Duration) {
	wantWords := o.WordTimeOffsets || o.Diarization

	doc := jsonDoc{
		File:       path,
		ElapsedMS:  elapsed.Milliseconds(),
		Passages:   make([]jsonPassage, 0, len(res.Results)),
		Transcript: joinPassages(res),
	}
	for _, r := range res.Results {
		jp := jsonPassage{
			Transcript: r.Transcript,
			Confidence: r.Confidence,
			Channel:    r.ChannelTag,
			AudioProc:  r.AudioProcessed,
		}
		if wantWords && len(r.Words) > 0 {
			jp.Words = make([]jsonWord, 0, len(r.Words))
			for _, w := range r.Words {
				jp.Words = append(jp.Words, jsonWord{
					Word:       w.Word,
					StartMS:    w.StartTime,
					EndMS:      w.EndTime,
					Confidence: w.Confidence,
					Speaker:    w.SpeakerTag,
				})
			}
		}
		doc.Passages = append(doc.Passages, jp)
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		fmt.Fprintf(os.Stderr, "%s encoding JSON: %v\n", t.Err.Render("error:"), err)
	}
}

// joinPassages concatenates passage transcripts the way the Python client's
// print_offline builds its final transcript.
func joinPassages(res *riva.RecognizeResult) string {
	var b strings.Builder
	for _, r := range res.Results {
		b.WriteString(r.Transcript)
	}
	return b.String()
}
