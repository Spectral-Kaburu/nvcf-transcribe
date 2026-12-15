package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"nvcf-transcribe/internal/boost"
	"nvcf-transcribe/internal/config"
	"nvcf-transcribe/internal/groq"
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

type inputFile struct {
	path string
	size int64
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	o, err := parseArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "groq-transcribe: %v\n", err)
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
	theme := ui.NewTheme(ui.DefaultPalette())
	if o.Help {
		renderHelp(theme, o)
		return exitOK
	}
	if o.Version {
		fmt.Printf("groq-transcribe %s (groq-asr)\n", version)
		return exitOK
	}

	o.Language = normalizeLanguage(o.Language)
	o.Model = strings.TrimSpace(o.Model)
	if err := o.validate(); err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", theme.Err.Render("error:"), err)
		return exitBadInput
	}
	files, err := inspectInputs(o.InputFiles)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", theme.Err.Render("error:"), err)
		return exitBadInput
	}
	boostPath, err := boost.DefaultPath()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", theme.Err.Render("error:"), err)
		return exitBadInput
	}
	if err := o.applyPersistentBoost(boostPath); err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", theme.Err.Render("error:"), err)
		return exitBadInput
	}

	client := groq.NewClient(o.APIKey, o.Server, time.Duration(o.TimeoutSec)*time.Second)
	result := exitOK
	for _, file := range files {
		if !o.Quiet {
			printFileHeader(theme, file, len(files) > 1)
		}
		code := transcribeOne(o, theme, client, file)
		if code == exitOK {
			continue
		}
		result = code
		if code == exitUnavail {
			return code
		}
	}
	return result
}

var allowedAudioExtensions = map[string]bool{
	"flac": true,
	"mp3":  true,
	"mp4":  true,
	"mpeg": true,
	"mpga": true,
	"m4a":  true,
	"ogg":  true,
	"wav":  true,
	"webm": true,
}

// inspectInputs validates the complete batch before any billable request.
func inspectInputs(paths []string) ([]inputFile, error) {
	files := make([]inputFile, 0, len(paths))
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if info.IsDir() {
			return nil, fmt.Errorf("%s is a directory, expected an audio file", path)
		}
		extension := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
		if !allowedAudioExtensions[extension] {
			return nil, fmt.Errorf("unsupported audio extension %q for %s (supported: flac, mp3, mp4, mpeg, mpga, m4a, ogg, wav, webm)", extension, path)
		}
		files = append(files, inputFile{path: path, size: info.Size()})
	}
	return files, nil
}

func (o *Options) applyPersistentBoost(path string) error {
	stored, err := boost.Load(path)
	if err != nil {
		return err
	}
	phrases := make([]string, 0, len(stored))
	for phrase := range stored {
		phrases = append(phrases, phrase)
	}
	sort.Strings(phrases)
	o.BoostedLMWords = append(o.BoostedLMWords, phrases...)
	return nil
}

func printFileHeader(theme *ui.Theme, file inputFile, multiple bool) {
	if multiple {
		fmt.Fprintln(os.Stderr, theme.Section.Render("▸ "+file.path))
	}
	fmt.Fprintf(os.Stderr, "  %s %s %s %s\n",
		theme.Label.Render("file"), theme.Desc.Render(file.path),
		theme.Muted.Render("size"), theme.Muted.Render(fmt.Sprintf("%d bytes", file.size)))
}

func transcribeOne(o *Options, theme *ui.Theme, client *groq.Client, file inputFile) int {
	start := time.Now()
	response, err := client.Transcribe(context.Background(), groq.TranscribeRequest{
		FilePath:       file.path,
		Model:          o.Model,
		Language:       o.Language,
		Prompt:         o.finalPrompt(),
		WordTimestamps: o.WordTimeOffsets,
	})
	elapsed := time.Since(start)
	if err != nil {
		return reportError(theme, file.path, o.Server, err)
	}
	if o.JSON {
		if err := printJSON(o, file.path, response, elapsed); err != nil {
			fmt.Fprintf(os.Stderr, "%s encoding JSON: %v\n", theme.Err.Render("error:"), err)
			return exitError
		}
	} else {
		printTranscript(o, theme, response, elapsed)
	}
	return exitOK
}

func reportError(theme *ui.Theme, path, server string, err error) int {
	switch groq.ClassifyError(err) {
	case groq.ErrorRejected:
		fmt.Fprintf(os.Stderr, "%s %s: %v\n", theme.Err.Render("error:"), path, err)
		return exitRejected
	case groq.ErrorUnavailable:
		fmt.Fprintf(os.Stderr, "%s cannot reach %s: %v\n", theme.Err.Render("error:"), server, err)
		return exitUnavail
	default:
		fmt.Fprintf(os.Stderr, "%s %s failed: %v\n", theme.Err.Render("error:"), path, err)
		return exitError
	}
}

type jsonDoc struct {
	File       string        `json:"file"`
	ElapsedMS  int64         `json:"elapsed_ms"`
	Passages   []jsonPassage `json:"passages"`
	Transcript string        `json:"transcript"`
}

type jsonPassage struct {
	Transcript string     `json:"transcript"`
	Confidence float32    `json:"confidence"`
	Channel    int32      `json:"channel_tag"`
	AudioProc  float64    `json:"audio_processed"`
	Words      []jsonWord `json:"words,omitempty"`
}

type jsonWord struct {
	Word       string  `json:"word"`
	StartMS    int32   `json:"start_ms"`
	EndMS      int32   `json:"end_ms"`
	Confidence float32 `json:"confidence"`
}

// convertTranscription adapts Groq segments to the existing CLI JSON shape.
// Confidence remains avg_logprob, a provider score rather than a percentage.
func convertTranscription(response *groq.Transcription, includeWords bool) []jsonPassage {
	segments := response.Segments
	count := len(segments)
	if count == 0 {
		count = 1
	}
	passages := make([]jsonPassage, count)
	if len(segments) == 0 {
		passages[0] = jsonPassage{Transcript: response.Text, Channel: 1, AudioProc: response.Duration}
	} else {
		for i, segment := range segments {
			passages[i] = jsonPassage{
				Transcript: segment.Text,
				Confidence: segment.AvgLogprob,
				Channel:    1,
				AudioProc:  response.Duration,
			}
		}
	}
	if !includeWords {
		return passages
	}
	for _, word := range response.Words {
		index := 0
		if len(segments) > 0 {
			index = passageIndexForWord(segments, word.Start)
		}
		passages[index].Words = append(passages[index].Words, jsonWord{
			Word:    word.Word,
			StartMS: int32(math.Round(word.Start * 1000)),
			EndMS:   int32(math.Round(word.End * 1000)),
		})
	}
	return passages
}

func passageIndexForWord(segments []groq.Segment, start float64) int {
	if start < segments[0].Start {
		return 0
	}
	if start > segments[len(segments)-1].Start {
		return len(segments) - 1
	}
	latest := 0
	for i, segment := range segments {
		if segment.Start <= start && segment.Start >= segments[latest].Start {
			latest = i
		}
	}
	return latest
}

func printJSON(o *Options, path string, response *groq.Transcription, elapsed time.Duration) error {
	doc := jsonDoc{
		File:       path,
		ElapsedMS:  elapsed.Milliseconds(),
		Passages:   convertTranscription(response, o.WordTimeOffsets),
		Transcript: response.Text,
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(doc)
}

func printTranscript(o *Options, theme *ui.Theme, response *groq.Transcription, elapsed time.Duration) {
	if o.Quiet {
		fmt.Println(response.Text)
		return
	}
	for _, passage := range convertTranscription(response, o.WordTimeOffsets) {
		fmt.Println(theme.Panel.Render(passage.Transcript))
		fmt.Println(theme.Muted.Render(fmt.Sprintf("  Confidence: %9.4f", passage.Confidence)))
		for _, word := range passage.Words {
			line := fmt.Sprintf("  %7.2fs - %7.2fs  %s  confidence=%.4f",
				float64(word.StartMS)/1000, float64(word.EndMS)/1000, word.Word, word.Confidence)
			fmt.Println(theme.Muted.Render(line))
		}
	}
	fmt.Fprintln(os.Stderr, theme.Muted.Render(fmt.Sprintf("  ✓ %.2fs audio in %.2fs", response.Duration, elapsed.Seconds())))
}
