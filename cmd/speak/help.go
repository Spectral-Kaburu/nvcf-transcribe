// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"strconv"
	"strings"

	"nvcf-transcribe/internal/audio"
	"nvcf-transcribe/internal/ui"
)

func printHelp() {
	theme := ui.NewTheme(ui.DefaultPalette())
	w := ui.TermWidth(70, 100)

	fmt.Print(theme.Title.Render("  speak"))
	fmt.Println(theme.Muted.Render("  Text-to-speech via NVIDIA Riva TTS on NVCF (NVIDIA Cloud Functions)"))
	fmt.Println()

	fmt.Println(theme.Section.Render("USAGE"))
	fmt.Println("  " + theme.Code.Render("speak [flags] <text to speak>"))
	fmt.Println("  " + theme.Code.Render("speak --text \"Hello world\" --output audio.wav"))
	fmt.Println("  " + theme.Code.Render("speak --text_file script.txt --list-voices"))
	fmt.Println()
	fmt.Println("  " + theme.Muted.Render("Reads .env from CWD, $HOME or the binary's directory."))

	printSection := func(title string, rows [][3]string) {
		fmt.Println(theme.SectionH.Render(title))
		width := maxFlagWidth(rows)
		for _, r := range rows {
			fmt.Println(theme.FlagLine(r[0], r[1], r[2], width))
		}
		fmt.Println()
	}

	printSection("CONNECTION", [][3]string{
		{"--function-id", "<id,...>", "Ordered comma-separated NVCF TTS function IDs (default: $NVCF_TTS_FUNCTION_ID)"},
		{"--api-key", "<key>", "NGC API key (default: $NVCF_API_KEY)"},
		{"--server", "<host:port>", "NVCF gRPC endpoint (default: " + defServer + ")"},
		{"--insecure", "", "Skip TLS certificate verification (still TLS)"},
		{"--plaintext", "", "No TLS at all; for local Riva servers"},
		{"--max-message-length", "<bytes>", "gRPC message cap, 4MB-1GB (default: 64MB)"},
		{"--timeout", "<seconds>", "Per-request timeout (default: 600)"},
		{"--env-file", "<path>", "Load a specific .env file before defaults"},
	})

	printSection("VOICE", [][3]string{
		{"--voice", "<name>", "Voice name, e.g. English-US.Female-1"},
		{"--language-code", "<BCP-47>", "Spoken language (default: " + defLanguage + ")"},
		{"--sample-rate", "<hz>", "Output sample rate, 8000-48000 (default: " + strconv.Itoa(defSample) + ")"},
		{"--encoding", "<enc>", "LINEAR_PCM | FLAC | OGGOPUS | ALAW | MULAW (default: LINEAR_PCM)"},
		{"--list-voices", "", "Merge voices offered by configured endpoints, then exit"},
	})

	printSection("TEXT", [][3]string{
		{"--text", "<string>", "Text to speak"},
		{"--text_file", "<path>", "Read text from a file; lines may be \"id|text\""},
		{"--word-time-offsets", "", "Print per-word start/end times (models that align)"},
	})

	printSection("ADVANCED", [][3]string{
		{"--custom-dictionary", "<path>", "File of \"grapheme  PHONEME\" lines (double space)"},
		{"--custom-configuration", "<k:v,...>", "Server-side model options"},
		{"--zero-shot-prompt", "<path>", "Audio prompt for zero-shot cloning (3-10s)"},
		{"--prompt-encoding", "<enc>", "Encoding of the prompt file"},
		{"--prompt-quality", "<1-40>", "Zero-shot prompt quality (default: " + strconv.Itoa(defQuality) + ")"},
		{"--prompt-text", "<string>", "Transcript of the zero-shot prompt"},
	})

	printSection("OUTPUT", [][3]string{
		{"-o, --output", "<path>", "Save audio to this path (default: not saved)"},
		{"--play / --no-play", "", "Play the audio (default: on)"},
		{"-s, --playback-speed, --rate", "<0.5-2.0>", "Playback speed multiplier (ffplay/cvlc only; default: 1.0)"},
		{"--player", "<name>", "Force a player: paplay, pw-play, ffplay, cvlc, aplay, play"},
		{"--duck / --no-duck", "", "Lower other apps' audio while playing (default: on)"},
		{"--duck-level", "<percent>", "How much other apps are ducked to (default: " + strconv.Itoa(audio.DefDuckPercent) + ")"},
		{"--stdout", "", "Pipe audio to stdout instead (implies --no-play)"},
		{"--json", "", "Print a machine-readable result object on stdout"},
		{"--stream", "", "Yield audio as it is synthesized"},
		{"--quiet", "", "No summary or timing lines"},
		{"--no-color", "", "Disable colored output"},
		{"--version", "", "Print version and exit"},
		{"--help", "", "Print this help and exit"},
	})

	printExamples(theme, w)
	printEnv(theme)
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
		{"speak --list-voices", "Merged voices from configured endpoints (talk.py JSON shape)"},
		{"speak --voice Chatterbox-Multilingual.en-US.Male --text \"hello\"", "Speaks aloud (default)"},
		{"speak --text \"hello\" --output keep.wav", "Save the audio too"},
		{"speak --text \"hello\" --no-play --output only.wav", "Save without playing"},
		{"speak --text_file script.txt --output audiobook.wav", "Synthesize a file of lines"},
		{"speak --stdout --text \"System message.\" | aplay", "Pipe audio to a player"},
		{"speak --text \"hello\" --duck --duck-level 30", "Speak over quieter music, restoring it after"},
	}
	for _, e := range ex {
		fmt.Println("  " + t.Code.Render(e[0]))
		if e[1] != "" {
			fmt.Println("      " + t.Muted.Render(ui.Wrap(e[1], w-8)))
		}
	}
	fmt.Println()
}

func printEnv(t *ui.Theme) {
	fmt.Println(t.SectionH.Render("ENVIRONMENT"))
	fmt.Println("  " + t.Desc.Render("Set in a .env file, the shell, or both (.env never overrides the shell):"))
	fmt.Println()
	fmt.Println("  " + t.FlagLine("NVCF_TTS_FUNCTION_ID", "", "Ordered comma-separated IDs for Riva TTS deployments", 26))
	fmt.Println("  " + t.FlagLine("NVCF_API_KEY", "", "NGC API key, starts with "+t.Code.Render("nvapi-"), 26))
	fmt.Println("  " + t.FlagLine("NVCF_SERVER", "", "Override default NVCF endpoint", 26))
	fmt.Println("  " + t.FlagLine("NVCF_TTS_LANGUAGE", "", "Default language code", 26))
	fmt.Println("  " + t.FlagLine("NVCF_TTS_VOICE", "", "Default voice when --voice is omitted", 26))
	fmt.Println()
	fmt.Println("  " + t.Muted.Render("ASR and TTS are separate NVCF deployments, so they take separate function IDs."))
	fmt.Println("  " + t.Muted.Render("Legacy names still honored for shared values: NGC_API_KEY, DEFAULT_LANGUAGE."))
	fmt.Println()
	fmt.Println("  " + t.Muted.Render("Exit codes: 0 ok - 1 error - 2 bad input - 3 endpoint unreachable - 4 rejected request"))
}
