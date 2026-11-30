// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"strings"

	"nvcf-transcribe/internal/ui"
)

// renderHelp prints the usage screen: a colored banner, grouped flag sections,
// an examples block and an environment table. Sections are laid out with
// two-column alignment so the eye can scan flags without re-reading prose.
func renderHelp(t *ui.Theme) {
	w := ui.TermWidth(70, 100)

	fmt.Print(t.Title.Render("  transcribe"))
	fmt.Println(t.Muted.Render("  Batch speech-to-text via NVIDIA Riva ASR on NVCF (NVIDIA Cloud Functions)"))
	fmt.Println()

	printUsage := func() {
		fmt.Println(t.Section.Render("USAGE"))
		fmt.Println("  " + t.Code.Render("transcribe [flags] <audio.wav> [more.wav ...]"))
		fmt.Println("  " + t.Code.Render("transcribe [flags] --input-file <audio.wav>"))
		fmt.Println()
		fmt.Println("  " + t.Muted.Render("Reads "+".env"+" from CWD, $HOME or the binary's directory."))
	}
	printUsage()

	// Sections keep related flags adjacent; order matches the request build
	// order (connection -> model -> features -> decoding -> output).
	printSection := func(title string, rows [][3]string) {
		fmt.Println(t.SectionH.Render(title))
		width := maxFlagWidth(rows)
		for _, r := range rows {
			fmt.Println(t.FlagLine(r[0], r[1], r[2], width))
		}
		fmt.Println()
	}

	printSection("CONNECTION", [][3]string{
		{"--function-id", "<id>", "NVCF ASR function ID (default: $NVCF_ASR_FUNCTION_ID)"},
		{"--api-key", "<key>", "NGC API key (default: $NVCF_API_KEY)"},
		{"--server", "<host:port>", "NVCF gRPC endpoint (default: " + defServer + ")"},
		{"--insecure", "", "Skip TLS certificate verification (still TLS)"},
		{"--plaintext", "", "No TLS at all; for local Riva servers"},
		{"--max-message-length", "<bytes>", "gRPC message cap, 4MB-1GB (default: 64MB)"},
		{"--timeout", "<seconds>", "Per-request timeout (default: 600)"},
		{"--env-file", "<path>", "Load a specific .env file before defaults"},
	})

	printSection("MODEL", [][3]string{
		{"--language-code", "<BCP-47>", "Spoken language (default: " + defLanguage + ")"},
		{"--model-name", "<name>", "Pin a specific deployed ASR model"},
		{"--max-alternatives", "<n>", "N-best alternatives per result (default: 1)"},
		{"--verbatim", "", "Disable inverse text normalization (raw text)"},
		{"--profanity-filter", "", "Mask profanity in transcripts"},
	})

	printSection("TIMING & SPEAKERS", [][3]string{
		{"--word-time-offsets", "", "Include per-word start/end times and confidence"},
		{"--diarization", "", "Tag each word with a speaker ID"},
		{"--diarization-max-speakers", "<n>", "Speaker cap for diarization (0 = server default)"},
	})

	printSection("PUNCTUATION & BOOSTING", [][3]string{
		{"--punctuation", "", "Automatic punctuation (default: on)"},
		{"--no-punctuation", "", "Turn punctuation off"},
		{"--boosted-lm-words", "<w,...>", "Words/phrases to bias toward (repeatable)"},
		{"--boosted-lm-score", "<float>", "Boost strength, 20-100 recommended (default: 4)"},
	})

	printSection("TUNING (VAD)", [][3]string{
		{"--start-history", "<ms>", "Start-of-speech window (default: server)"},
		{"--start-threshold", "<float>", "Start likelihood threshold"},
		{"--stop-history", "<ms>", "End-of-speech window (default: server)"},
		{"--stop-threshold", "<float>", "End likelihood threshold"},
		{"--stop-history-eou", "<ms>", "Two-pass EOU first window"},
		{"--stop-threshold-eou", "<float>", "Two-pass EOU threshold"},
		{"--custom-configuration", "<k:v,...>", "Server-side plugin options"},
	})

	printSection("OUTPUT", [][3]string{
		{"--json", "", "Emit passages as JSON (long audio is split into passages)"},
		{"--raw", "", "Send file bytes verbatim (skip WAV header parsing)"},
		{"--quiet", "", "No banner, decoration or progress"},
		{"--no-color", "", "Disable colored output"},
		{"--version", "", "Print version and exit"},
		{"--help", "", "Print this help and exit"},
	})

	printExamples(t, w)
	printEnv(t)
}

func maxFlagWidth(rows [][3]string) int {
	n := 0
	for _, r := range rows {
		l := len(strings.TrimSpace(r[0]))
		if r[1] != "" {
			l += 1 + len(r[1])
		}
		if l > n {
			n = l
		}
	}
	return n
}

func printExamples(t *ui.Theme, w int) {
	fmt.Println(t.SectionH.Render("EXAMPLES"))
	ex := [][2]string{
		{"transcribe meeting.wav", "Basic transcription, English, punctuation on"},
		{"transcribe call.wav --word-time-offsets", "Per-word timings"},
		{"transcribe interview.wav --diarization", "Speaker-tagged words (implies word timings)"},
		{"transcribe es-MX.wav --language-code es-MX", "Spanish (Latin America)"},
		{"transcribe --model-name parakeet ...", "Pin a deployed model"},
		{"transcribe talk.wav --boosted-lm-words Kubernetes", "Bias rare vocabulary"},
		{"transcribe lecture.wav --json", "Passages as JSON (long audio is split)"},
		{"transcribe --function-id f-abc --api-key nvapi-... clip.wav", "Override env credentials"},
		{"transcribe ~/notes/*.wav --quiet", "Batch glob, transcript lines only"},
	}
	for _, e := range ex {
		fmt.Println("  " + t.Code.Render(e[0]))
		fmt.Println("      " + t.Muted.Render(ui.Wrap(e[1], w-8)))
	}
	fmt.Println()
}

func printEnv(t *ui.Theme) {
	fmt.Println(t.SectionH.Render("ENVIRONMENT"))
	fmt.Println("  " + t.Desc.Render("Set in a .env file, the shell, or both (.env never overrides the shell):"))
	fmt.Println()
	fmt.Println("  " + t.FlagLine("NVCF_ASR_FUNCTION_ID", "", "Function ID for the Riva ASR deployment", 26))
	fmt.Println("  " + t.FlagLine("NVCF_API_KEY", "", "NGC API key, starts with "+t.Code.Render("nvapi-"), 26))
	fmt.Println("  " + t.FlagLine("NVCF_SERVER", "", "Override default NVCF endpoint", 26))
	fmt.Println("  " + t.FlagLine("NVCF_ASR_LANGUAGE", "", "Default language code", 26))
	fmt.Println()
	fmt.Println("  " + t.Muted.Render("Legacy names, still honored: NVCF_FUNCTION_ID (= ASR), NGC_API_KEY, DEFAULT_LANGUAGE."))
	fmt.Println()
	fmt.Println("  " + t.Muted.Render("Exit codes: 0 ok - 1 error - 2 bad input - 3 endpoint unreachable - 4 rejected request"))
}
