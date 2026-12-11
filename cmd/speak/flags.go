// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"nvcf-transcribe/internal/config"
)

// Options is the fully resolved CLI configuration for speak.
type Options struct {
	Text        string
	TextSet     bool // true when --text or a positional was given
	TextFiles   []string
	TextFileSet bool // true when --text_file was given

	FunctionIDs []string
	APIKey      string
	Server      string

	LanguageCode string
	VoiceName    string

	Encoding    string // LINEAR_PCM | FLAC | OGGOPUS
	SampleRate  int
	WordOffsets bool

	CustomDictionary map[string]string
	CustomConfig     map[string]string

	PromptFile     string
	PromptEncoding string
	PromptQuality  int
	PromptText     string

	Output        string
	Stream        bool
	Play          bool    // play the synthesized audio (default on; --no-play disables)
	PlaybackSpeed float64 // client-side playback speed multiplier (0.5-2.0)
	Player        string  // force a specific player instead of auto-detecting
	Duck          bool    // lower other applications' audio while playing (default on)
	DuckLevel     int     // percent of their current volume other apps are ducked to
	RawStdout     bool
	ListVoices    bool
	JSON          bool
	Quiet         bool
	NoColor       bool
	Insecure      bool
	Plaintext     bool // no TLS at all; for local Riva servers
	MaxMsgLen     int
	TimeoutSec    int

	EnvFile string
	Help    bool
	Version bool
}

const (
	defServer    = "grpc.nvcf.nvidia.com:443"
	defLanguage  = "en-US"
	defSample    = 22050
	defEncoding  = "LINEAR_PCM"
	defMaxMsgLen = 64 * 1024 * 1024
	defQuality   = 20
	defTimeout   = 600
)

// validEncodings maps the flag spelling to the proto enum name, so a typo is
// rejected locally instead of by the server.
var validEncodings = []string{"LINEAR_PCM", "FLAC", "OGGOPUS", "ALAW", "MULAW"}

func parseArgs(args []string) (*Options, error) {
	o := &Options{
		Server:        config.Server(defServer),
		LanguageCode:  config.Language(config.ScopeTTS, defLanguage),
		VoiceName:     config.Voice(),
		Encoding:      defEncoding,
		SampleRate:    defSample,
		MaxMsgLen:     defMaxMsgLen,
		TimeoutSec:    defTimeout,
		PromptQuality: defQuality,
		CustomConfig:  map[string]string{},
		Play:          true, // autoplay is the default action
		Duck:          true, // ducking other applications is the default action
		DuckLevel:     40,
		PlaybackSpeed: 1.0, // default: normal speed
	}
	o.FunctionIDs = parseFunctionIDs(config.FunctionID(config.ScopeTTS))
	o.APIKey = config.APIKey()

	var texts []string
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "--" {
			texts = append(texts, args[i+1:]...)
			break
		}
		// talk.py uses "-o" for output; accept short flags by normalizing a
		// lone "-x" to its long form before the switch below.
		if len(a) == 2 && strings.HasPrefix(a, "-") {
			a = "--" + a[1:]
		}
		if !strings.HasPrefix(a, "--") {
			texts = append(texts, a)
			i++
			continue
		}
		name := a[2:]
		var inline string
		hasInline := false
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			inline = name[eq+1:]
			name = name[:eq]
			hasInline = true
		}

		next := func() (string, error) {
			if hasInline {
				return inline, nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("flag --%s requires a value", name)
			}
			i++
			return args[i], nil
		}

		switch name {
		case "help", "h":
			o.Help = true
		case "version", "V":
			o.Version = true
		case "env-file":
			v, err := next()
			if err != nil {
				return nil, err
			}
			o.EnvFile = v
		case "text":
			v, err := next()
			if err != nil {
				return nil, err
			}
			o.Text = v
			o.TextSet = true
		case "text_file", "text-file", "input-file":
			v, err := next()
			if err != nil {
				return nil, err
			}
			o.TextFiles = append(o.TextFiles, v)
			o.TextFileSet = true
		case "function-id":
			v, err := next()
			if err != nil {
				return nil, err
			}
			o.FunctionIDs = parseFunctionIDs(v)
		case "api-key":
			v, err := next()
			if err != nil {
				return nil, err
			}
			o.APIKey = v
		case "server":
			v, err := next()
			if err != nil {
				return nil, err
			}
			o.Server = v
		case "language-code", "language":
			v, err := next()
			if err != nil {
				return nil, err
			}
			o.LanguageCode = v
		case "voice":
			v, err := next()
			if err != nil {
				return nil, err
			}
			o.VoiceName = v
		case "encoding":
			v, err := next()
			if err != nil {
				return nil, err
			}
			up := strings.ToUpper(strings.TrimSpace(v))
			if !contains(validEncodings, up) {
				return nil, fmt.Errorf("--encoding expects one of %s, got %q", strings.Join(validEncodings, "|"), v)
			}
			o.Encoding = up
		case "sample-rate", "sample-rate-hz":
			v, err := next()
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 8000 || n > 48000 {
				return nil, fmt.Errorf("--sample-rate expects Hz in [8000, 48000], got %q", v)
			}
			o.SampleRate = n
		case "word-time-offsets", "timings":
			if err := setBool(&o.WordOffsets, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "custom-dictionary":
			v, err := next()
			if err != nil {
				return nil, err
			}
			// talk.py takes a file whose lines are "grapheme  PHONEME" —
			// separated by a double space, not a colon.
			cd, err := readDictionaryFile(v)
			if err != nil {
				return nil, err
			}
			if o.CustomDictionary == nil {
				o.CustomDictionary = map[string]string{}
			}
			for k, val := range cd {
				o.CustomDictionary[k] = val
			}
		case "custom-configuration":
			v, err := next()
			if err != nil {
				return nil, err
			}
			cc, err := parseCustomConfig(v)
			if err != nil {
				return nil, err
			}
			for k, val := range cc {
				o.CustomConfig[k] = val
			}
		case "prompt-file", "zero-shot-prompt":
			v, err := next()
			if err != nil {
				return nil, err
			}
			o.PromptFile = v
		case "prompt-encoding":
			v, err := next()
			if err != nil {
				return nil, err
			}
			up := strings.ToUpper(strings.TrimSpace(v))
			if !contains(validEncodings, up) {
				return nil, fmt.Errorf("--prompt-encoding expects one of %s, got %q", strings.Join(validEncodings, "|"), v)
			}
			o.PromptEncoding = up
		case "prompt-quality":
			v, err := next()
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 40 {
				return nil, fmt.Errorf("--prompt-quality expects 1-40, got %q", v)
			}
			o.PromptQuality = n
		case "prompt-text":
			v, err := next()
			if err != nil {
				return nil, err
			}
			o.PromptText = v
		case "output", "output-file", "o":
			v, err := next()
			if err != nil {
				return nil, err
			}
			o.Output = v
		case "stream", "online":
			if err := setBool(&o.Stream, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "play", "play-audio":
			if err := setBool(&o.Play, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "no-play":
			o.Play = false
		case "player":
			v, err := next()
			if err != nil {
				return nil, err
			}
			o.Player = v
		case "playback-speed", "rate", "s":
			v, err := next()
			if err != nil {
				return nil, err
			}
			speed, err := strconv.ParseFloat(v, 64)
			if err != nil || speed < 0.5 || speed > 2.0 {
				return nil, fmt.Errorf("--%s expects a float in [0.5, 2.0], got %q", name, v)
			}
			o.PlaybackSpeed = speed
		case "duck", "duck-audio":
			if err := setBool(&o.Duck, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "no-duck":
			o.Duck = false
		case "duck-level", "duck-percent":
			v, err := next()
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 100 {
				return nil, fmt.Errorf("--%s expects a percent in [1, 100], got %q", name, v)
			}
			o.DuckLevel = n
		case "stdout":
			if err := setBool(&o.RawStdout, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "list-voices":
			o.ListVoices = true
		case "json":
			if err := setBool(&o.JSON, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "quiet", "q":
			if err := setBool(&o.Quiet, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "no-color":
			if err := setBool(&o.NoColor, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "insecure":
			if err := setBool(&o.Insecure, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "plaintext":
			if err := setBool(&o.Plaintext, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "max-message-length":
			v, err := next()
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 4*1024*1024 || n > 1024*1024*1024 {
				return nil, fmt.Errorf("--%s expects bytes in [4MB, 1GB], got %q", name, v)
			}
			o.MaxMsgLen = n
		case "timeout":
			v, err := next()
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return nil, fmt.Errorf("--%s expects seconds, got %q", name, v)
			}
			o.TimeoutSec = n
		default:
			return nil, fmt.Errorf("unknown flag --%s (run 'speak --help')", name)
		}
		i++
	}

	// Positional args are a convenience superset of talk.py, which has no
	// positional text: they are only treated as text when --text_file was not
	// given, so "speak --text_file f.txt extra" cannot look like both flags.
	if len(texts) > 0 && !o.TextFileSet {
		o.Text = strings.Join(texts, " ")
		o.TextSet = true
	}
	if o.TextFileSet {
		if err := o.applyFileText(); err != nil {
			return nil, err
		}
	}
	return o, nil
}

// applyFileText reads --text_file contents into Text, mirroring talk.py: lines
// may carry a "file_id|text" prefix (the file_id is dropped), and the texts are
// joined with a space so one audio file is produced.
func (o *Options) applyFileText() error {
	var parts []string
	for _, f := range o.TextFiles {
		data, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("read %s: %w", f, err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if _, text, ok := strings.Cut(line, "|"); ok {
				line = strings.TrimSpace(text)
			}
			if line != "" {
				parts = append(parts, line)
			}
		}
	}
	if len(parts) > 0 {
		o.Text = strings.Join(parts, " ")
	}
	return nil
}

func setBool(target *bool, name string, hasInline bool, inline string) error {
	if !hasInline {
		*target = true
		return nil
	}
	v, err := strconv.ParseBool(inline)
	if err != nil {
		return fmt.Errorf("--%s expects true or false, got %q", name, inline)
	}
	*target = v
	return nil
}

// parseFunctionIDs splits an ordered comma-separated list, discarding empty
// entries and duplicate IDs while preserving the first occurrence.
func parseFunctionIDs(raw string) []string {
	var ids []string
	for _, id := range strings.Split(raw, ",") {
		id = strings.TrimSpace(id)
		if id == "" || contains(ids, id) {
			continue
		}
		ids = append(ids, id)
	}
	return ids
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

// readDictionaryFile reads a pronunciation dictionary in talk.py's format:
// one "grapheme  PHONEME" pair per line, split on a double space. Malformed
// lines are warned about and skipped, matching read_file_to_dict.
func readDictionaryFile(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	out := map[string]string{}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		key, value, ok := strings.Cut(line, "  ")
		if !ok {
			stderr.Warning(fmt.Errorf("skipping malformed dictionary line %d: %q", i+1, line))
			continue
		}
		if k := strings.TrimSpace(key); k != "" {
			out[k] = strings.TrimSpace(value)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no valid entries found in %s", path)
	}
	return out, nil
}

// parseDictionary parses "word:PHONEME,other:PHONEME" pairs.
func parseDictionary(s string) (map[string]string, error) {
	out := map[string]string{}
	for _, pair := range strings.Split(s, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		k, v, ok := strings.Cut(pair, ":")
		if !ok || k == "" {
			return nil, fmt.Errorf("--custom-dictionary expects <grapheme:phoneme,...>, got %q", pair)
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out, nil
}

// parseCustomConfig parses "key:value,key:value" pairs.
func parseCustomConfig(s string) (map[string]string, error) {
	out := map[string]string{}
	for _, pair := range strings.Split(s, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		k, v, ok := strings.Cut(pair, ":")
		if !ok || k == "" {
			return nil, fmt.Errorf("--custom-configuration expects <key:value,...>, got %q", pair)
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out, nil
}

// validate checks inputs before any network work starts.
func (o *Options) validate() error {
	if o.Help || o.Version {
		return nil
	}
	if o.ListVoices {
		if len(o.FunctionIDs) == 0 {
			return config.Err("NVCF function ID not set", "NVCF_TTS_FUNCTION_ID", "--function-id")
		}
		if o.APIKey == "" {
			return config.Err("NGC API key not set", "NVCF_API_KEY", "--api-key")
		}
		return nil
	}
	if o.TextFileSet && o.TextSet {
		return fmt.Errorf("cannot provide both text and text_file at the same time")
	}
	if strings.TrimSpace(o.Text) == "" {
		return fmt.Errorf("no text given (pass text as arguments, --text, or --text_file; see 'speak --help')")
	}
	if len(o.FunctionIDs) == 0 {
		return config.Err("NVCF function ID not set", "NVCF_TTS_FUNCTION_ID", "--function-id")
	}
	if o.APIKey == "" {
		return config.Err("NGC API key not set", "NVCF_API_KEY", "--api-key")
	}
	if o.APIKey != "" && !strings.HasPrefix(o.APIKey, "nvapi-") {
		return fmt.Errorf("NGC_API_KEY should start with 'nvapi-'")
	}
	// --json writes one object to stdout, and --stdout writes the audio there.
	// Mixing them would interleave bytes into whichever consumer read them, so
	// the audio (the actual output of this command) wins the conflict.
	if o.JSON && o.RawStdout {
		return fmt.Errorf("--json and --stdout conflict: --json writes a JSON object to stdout, which is already carrying the audio")
	}
	return nil
}
