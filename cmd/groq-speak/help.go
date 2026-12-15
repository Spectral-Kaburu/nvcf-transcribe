package main

import (
	"fmt"
	"strings"

	"nvcf-transcribe/internal/config"
	"nvcf-transcribe/internal/ui"
)

func renderHelp(theme *ui.Theme, o *Options) {
	fmt.Print(theme.Title.Render("  groq-speak"))
	fmt.Println(theme.Muted.Render("  Whole-WAV text-to-speech through Groq's Orpheus preview models"))
	fmt.Println()
	fmt.Println(theme.Section.Render("USAGE"))
	fmt.Println("  " + theme.Code.Render("groq-speak [flags] <text to speak>"))
	fmt.Println("  " + theme.Code.Render("groq-speak --text 'Hello from Groq.' --no-play --output speech.wav"))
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
		{"--timeout", "<seconds>", "Synthesis HTTP timeout (default: 600)"},
		{"--env-file", "<path>", "Load a specific .env file before resolving defaults"},
	})
	printSection("MODEL & VOICE", [][3]string{
		{"--model", "<name>", "Default: canopylabs/orpheus-v1-english; custom models need --voice"},
		{"--voice", "<name>", "Voice override (defaults: hannah for English, fahad for Saudi Arabic)"},
		{"--list-voices", "", "Print the local English/Saudi voice catalogs without HTTP"},
	})
	printSection("TEXT", [][3]string{
		{"--text", "<string>", "Text to synthesize; positional words are joined with spaces"},
		{"--text_file, --text-file", "<path>", "Read joined lines; each may have a file_id|text prefix"},
	})
	printSection("OUTPUT", [][3]string{
		{"-o, --output", "<path>", "Save Groq's WAV bytes verbatim"},
		{"--stdout", "", "Write the WAV to stdout; do not play or save it"},
		{"--no-play", "", "Disable default playback"},
		{"--player", "<name>", "pw-play, paplay, ffplay, cvlc, aplay or play"},
		{"--playback-speed", "<0.5-2.0>", "Playback speed (ffplay/cvlc; default: 1.0)"},
		{"--duck / --no-duck", "", "Duck other audio during playback (default: on)"},
		{"--duck-level", "<percent>", "Other applications' volume during playback (default: 40)"},
		{"--json", "", "Print ok, elapsed_seconds and nullable file as JSON"},
		{"--quiet", "", "Suppress summaries, not errors"},
		{"--no-color", "", "Disable colored output"},
		{"--version", "", "Print version and exit"},
		{"--help", "", "Print this help and exit"},
	})

	fmt.Println(theme.SectionH.Render("PREVIEW CONSTRAINTS"))
	fmt.Println("  " + theme.Desc.Render("Known Orpheus models accept at most 200 runes and return WAV only."))
	fmt.Println("  " + theme.Muted.Render("The catalog covers English and Saudi Arabic preview models; Swahili TTS is not claimed."))
	fmt.Println("  " + theme.Muted.Render("Custom model-plus-voice requests are sent unchanged and use server-side input limits."))
	fmt.Println()
	fmt.Println(theme.SectionH.Render("ENVIRONMENT"))
	for _, row := range [][2]string{
		{"GROQ_API_KEY", "Required for synthesis"},
		{"GROQ_BASE_URL", "Override the API base URL"},
		{"GROQ_TTS_MODEL", "Default TTS model"},
		{"GROQ_TTS_VOICE", "Default or custom-model voice"},
	} {
		fmt.Println("  " + theme.FlagLine(row[0], "", row[1], 22))
	}
	fmt.Println()
	fmt.Println("  " + theme.Muted.Render("Exit codes: 0 ok - 1 error - 2 bad input - 3 unavailable - 4 rejected request"))
}
