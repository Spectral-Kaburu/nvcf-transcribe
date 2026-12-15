package main

import (
	"fmt"
	"strings"

	"nvcf-transcribe/internal/config"
	"nvcf-transcribe/internal/ui"
)

func renderHelp(theme *ui.Theme, o *Options) {
	fmt.Print(theme.Title.Render("  groq-transcribe"))
	fmt.Println(theme.Muted.Render("  Batch multilingual speech-to-text through Groq's Whisper API"))
	fmt.Println()
	fmt.Println(theme.Section.Render("USAGE"))
	fmt.Println("  " + theme.Code.Render("groq-transcribe [flags] <audio-file> [more-audio-files ...]"))
	fmt.Println("  " + theme.Muted.Render("Reads .env from CWD, $HOME or the binary's directory."))

	printSection := func(title string, rows [][3]string) {
		fmt.Println(theme.SectionH.Render(title))
		width := 0
		for _, row := range rows {
			length := len(strings.TrimSpace(row[0]))
			if row[1] != "" {
				length += 1 + len(row[1])
			}
			if length > width {
				width = length
			}
		}
		for _, row := range rows {
			fmt.Println(theme.FlagLine(row[0], row[1], row[2], width))
		}
		fmt.Println()
	}

	printSection("CONNECTION", [][3]string{
		{"--api-key", "<key>", "Groq API key (default: $GROQ_API_KEY; current: " + config.MaskKey(o.APIKey) + ")"},
		{"--server", "<url>", "OpenAI-compatible base URL (default: https://api.groq.com/openai/v1)"},
		{"--timeout", "<seconds>", "Per-file HTTP timeout (default: 600)"},
		{"--env-file", "<path>", "Load a specific .env file before resolving defaults"},
	})
	printSection("MODEL & LANGUAGE", [][3]string{
		{"--model, --model-name", "<name>", "Any Groq ASR model (default: whisper-large-v3-turbo)"},
		{"--language, --language-code", "<code>", "Language code; regions normalize (sw-KE -> sw), auto detects"},
		{"--prompt", "<text>", "Optional Whisper context/style prompt (server limit: 224 tokens)"},
		{"--boosted-lm-words, --boost", "<w,...>", "Repeatable phrases appended to prompt; no score is sent"},
	})
	printSection("OUTPUT", [][3]string{
		{"--word-time-offsets", "", "Request and include per-word start/end times"},
		{"--json", "", "Emit file, passages, transcript and optional words as JSON"},
		{"--quiet", "", "Print the top-level transcript once, without decorations"},
		{"--no-color", "", "Disable colored output"},
		{"--version", "", "Print version and exit"},
		{"--help", "", "Print this help and exit"},
	})

	fmt.Println(theme.SectionH.Render("EXAMPLES"))
	for _, example := range [][2]string{
		{"groq-transcribe meeting.wav", "Default whisper-large-v3-turbo transcription"},
		{"groq-transcribe --language sw clip.m4a", "Kiswahili; M4A bytes are uploaded without local decoding"},
		{"groq-transcribe --language auto --model whisper-large-v3 clip.mp3", "Auto-detect language with full Whisper v3"},
		{"groq-transcribe --prompt 'Swahili greeting' --boost Habari clip.m4a", "Prompt plus persistent vocabulary"},
		{"groq-transcribe --word-time-offsets --json clip.m4a", "Machine-readable passages and timings"},
	} {
		fmt.Println("  " + theme.Code.Render(example[0]))
		fmt.Println("      " + theme.Muted.Render(example[1]))
	}
	fmt.Println()
	fmt.Println(theme.SectionH.Render("INPUT & SCORES"))
	fmt.Println("  " + theme.Desc.Render("Formats: flac, mp3, mp4, mpeg, mpga, m4a, ogg, wav, webm (case-insensitive)."))
	fmt.Println("  " + theme.Muted.Render("Files are uploaded whole. Groq enforces account-specific size and prompt limits."))
	fmt.Println("  " + theme.Muted.Render("Confidence is the raw avg_logprob provider score, not a percentage; it may be negative."))
	fmt.Println()
	fmt.Println(theme.SectionH.Render("ENVIRONMENT"))
	for _, row := range [][2]string{
		{"GROQ_API_KEY", "Required API key"},
		{"GROQ_BASE_URL", "Override the API base URL"},
		{"GROQ_ASR_MODEL", "Default ASR model"},
		{"GROQ_ASR_LANGUAGE", "Default language; use auto for detection"},
	} {
		fmt.Println("  " + theme.FlagLine(row[0], "", row[1], 22))
	}
	fmt.Println()
	fmt.Println("  " + theme.Muted.Render("Exit codes: 0 ok - 1 error - 2 bad input - 3 unavailable - 4 rejected request"))
}
