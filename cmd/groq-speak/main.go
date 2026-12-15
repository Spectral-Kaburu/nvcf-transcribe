package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"nvcf-transcribe/internal/audio"
	"nvcf-transcribe/internal/config"
	"nvcf-transcribe/internal/groq"
	"nvcf-transcribe/internal/play"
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

type voiceCatalog struct {
	Language     string
	DefaultVoice string
	Voices       []string
}

// voiceCatalogs is the documented local catalog; Groq has no voice-list API.
var voiceCatalogs = map[string]voiceCatalog{
	"canopylabs/orpheus-v1-english": {
		Language:     "en",
		DefaultVoice: "hannah",
		Voices:       []string{"autumn", "diana", "hannah", "austin", "daniel", "troy"},
	},
	"canopylabs/orpheus-arabic-saudi": {
		Language:     "ar-SA",
		DefaultVoice: "fahad",
		Voices:       []string{"abdullah", "fahad", "sultan", "lulwa", "noura", "aisha"},
	},
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	o, err := parseArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "groq-speak: %v\n", err)
		return exitBadInput
	}
	if o.EnvFile != "" {
		config.LoadDotEnv(filepath.Dir(o.EnvFile))
	} else {
		executable, _ := os.Executable()
		config.LoadDotEnv(filepath.Dir(executable))
	}
	o.applyEnvDefaults()
	if o.NoColor {
		_ = os.Setenv("NO_COLOR", "1")
	}
	if o.Help {
		renderHelp(ui.NewTheme(ui.DefaultPalette()), o)
		return exitOK
	}
	if o.Version {
		fmt.Printf("groq-speak %s (groq-tts)\n", version)
		return exitOK
	}
	theme := ui.NewStderrTheme(ui.DefaultPalette())
	if o.ListVoices {
		return listVoices(theme, o.Model)
	}
	if err := o.validate(); err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", theme.Err.Render("error:"), err)
		return exitBadInput
	}

	client := groq.NewClient(o.APIKey, o.Server, time.Duration(o.TimeoutSec)*time.Second)
	start := time.Now()
	data, err := client.Speech(context.Background(), groq.SpeechRequest{Model: o.Model, Voice: o.VoiceName, Input: o.Text})
	if err != nil {
		return reportError(theme, err)
	}

	if o.RawStdout {
		written, err := os.Stdout.Write(data)
		if err == nil && written != len(data) {
			err = io.ErrShortWrite
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s write WAV to stdout: %v\n", theme.Err.Render("error:"), err)
			return exitError
		}
		return exitOK
	}
	if o.Output != "" {
		if err := os.WriteFile(o.Output, data, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "%s %v\n", theme.Err.Render("error:"), err)
			return exitError
		}
		if !o.Quiet {
			fmt.Fprintf(os.Stderr, "✓ %s (%d bytes) voice %s\n", o.Output, len(data), o.VoiceName)
		}
	}

	code := exitOK
	if o.Play {
		code = playReturnedWAV(o, data, theme)
	}
	elapsed := time.Since(start)
	if !o.Quiet {
		printTimingSummary(theme, elapsed)
	}
	if o.JSON {
		printJSONResult(theme, o, elapsed, code)
	}
	return code
}

func listVoices(theme *ui.Theme, model string) int {
	if _, ok := voiceCatalogs[model]; !ok {
		fmt.Fprintf(os.Stderr, "%s no local voice catalog for model %q; --voice can be used directly for custom models\n",
			theme.Err.Render("error:"), model)
		return exitRejected
	}
	// The current documentation has one language per model. Include the other
	// known catalog as well so one invocation prints the complete static table.
	out := make(map[string]struct {
		Voices []string `json:"voices"`
	}, len(voiceCatalogs))
	for _, entry := range voiceCatalogs {
		out[entry.Language] = struct {
			Voices []string `json:"voices"`
		}{Voices: entry.Voices}
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "    ")
	if err := encoder.Encode(out); err != nil {
		fmt.Fprintf(os.Stderr, "%s encode voice catalog: %v\n", theme.Err.Render("error:"), err)
		return exitError
	}
	return exitOK
}

func reportError(theme *ui.Theme, err error) int {
	switch groq.ClassifyError(err) {
	case groq.ErrorRejected:
		fmt.Fprintf(os.Stderr, "%s request rejected: %v\n", theme.Err.Render("error:"), err)
		return exitRejected
	case groq.ErrorUnavailable:
		fmt.Fprintf(os.Stderr, "%s endpoint unreachable: %v\n", theme.Err.Render("error:"), err)
		return exitUnavail
	default:
		fmt.Fprintf(os.Stderr, "%s %v\n", theme.Err.Render("error:"), err)
		return exitError
	}
}

func playReturnedWAV(o *Options, data []byte, theme *ui.Theme) int {
	path, cleanup, err := stageForPlayback(data)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", theme.Err.Render("error:"), err)
		return exitError
	}
	defer cleanup()

	if o.Duck {
		ducker := audio.New(audio.BackendAuto, o.DuckLevel)
		if err := ducker.Duck(); err != nil {
			fmt.Fprintf(os.Stderr, "%s ducking disabled: %v\n", theme.Warn.Render("warning:"), err)
		} else {
			defer func() {
				if err := ducker.Restore(); err != nil {
					fmt.Fprintf(os.Stderr, "%s restore audio levels: %v\n", theme.Warn.Render("warning:"), err)
				}
			}()
		}
	}

	player, _, err := play.Find(o.Player, play.PCMLinear, o.PlaybackSpeed)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s cannot play %s: %v\n", theme.Err.Render("error:"), path, err)
		return exitError
	}
	speed := o.PlaybackSpeed
	if speed != 1.0 && player.Name != "ffplay" && player.Name != "cvlc" {
		fmt.Fprintf(os.Stderr, "%s player %q does not support playback speed; playing at normal speed\n",
			theme.Warn.Render("warning:"), player.Name)
		speed = 1.0
	}
	if err := play.Play(player, path, speed); err != nil {
		fmt.Fprintf(os.Stderr, "%s playback failed: %v\n", theme.Err.Render("error:"), err)
		return exitError
	}
	return exitOK
}

func stageForPlayback(data []byte) (string, func(), error) {
	file, err := os.CreateTemp("", "groq-speak-*.wav")
	if err != nil {
		return "", nil, err
	}
	path := file.Name()
	cleanup := func() {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "warning: remove temporary audio %s: %v\n", path, err)
		}
	}
	written, err := file.Write(data)
	if err == nil && written != len(data) {
		err = io.ErrShortWrite
	}
	if err != nil {
		_ = file.Close()
		cleanup()
		return "", nil, err
	}
	if err := file.Close(); err != nil {
		cleanup()
		return "", nil, err
	}
	return path, cleanup, nil
}

type jsonResult struct {
	OK             bool    `json:"ok"`
	ElapsedSeconds float64 `json:"elapsed_seconds"`
	File           *string `json:"file"`
}

func printJSONResult(theme *ui.Theme, o *Options, elapsed time.Duration, code int) {
	result := jsonResult{OK: code == exitOK, ElapsedSeconds: round2(elapsed.Seconds())}
	if o.Output != "" {
		result.File = &o.Output
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "    ")
	if err := encoder.Encode(result); err != nil {
		fmt.Fprintf(os.Stderr, "%s encode JSON result: %v\n", theme.Err.Render("error:"), err)
	}
}

func round2(value float64) float64 {
	return float64(int64(value*100+0.5)) / 100
}

func printTimingSummary(theme *ui.Theme, elapsed time.Duration) {
	seconds := elapsed.Seconds()
	line := theme.OK.Render(fmt.Sprintf("✓ done in %.2fs", seconds))
	if seconds >= 25 {
		line = theme.Err.Render(fmt.Sprintf("✗ slow: done in %.2fs", seconds))
	} else if seconds >= 5 {
		line = theme.Warn.Render(fmt.Sprintf("! done in %.2fs", seconds))
	}
	fmt.Fprintln(os.Stderr, line)
}
