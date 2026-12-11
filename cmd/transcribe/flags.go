// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"strconv"
	"strings"

	"nvcf-transcribe/internal/config"
)

// Options is the fully resolved CLI configuration.
type Options struct {
	InputFiles []string

	FunctionID string
	APIKey     string
	Server     string

	LanguageCode string
	ModelName    string

	Alternatives int
	Punctuation  bool

	WordTimeOffsets bool
	ProfanityFilter bool
	Verbatim        bool
	Diarization     bool
	DiarMaxSpeakers int

	BoostedLMWords []string
	BoostedLMScore float32
	boostScoreSet  bool

	StartHistory   int
	StartThreshold float32
	StopHistory    int
	StopThreshold  float32
	StopHistoryEOU int
	StopThreshEOU  float32

	CustomConfig map[string]string

	Insecure   bool
	Plaintext  bool // no TLS at all; for local Riva servers
	MaxMsgLen  int
	JSON       bool
	Raw        bool // raw audio pass-through: no WAV header parsing
	Quiet      bool // suppress banner and decorations
	NoColor    bool
	TimeoutSec int

	EnvFile string
	Help    bool
	Version bool
}

// defaults mirrors the Python wrapper's defaults, overridable by environment.
const (
	defServer     = "grpc.nvcf.nvidia.com:443"
	defLanguage   = "en-US"
	defAlt        = 1
	defMaxMsgLen  = 64 * 1024 * 1024
	defBoostScore = 4.0
	defTimeout    = 600
)

// boolFlag consumes "--flag" and, when the word after it is a bool literal,
// "--flag=true"; otherwise it is a store_true flag.
type boolFlag struct {
	target *bool
	set    bool
}

func (b *boolFlag) value() string { return strconv.FormatBool(*b.target) }

// parseArgs implements the CLI grammar: long flags, repeatable flags and one or
// more positional audio paths. Parsing stops at the first positional so paths
// that begin with '-' can follow "--".
func parseArgs(args []string) (*Options, error) {
	o := &Options{
		Server:          config.Server(defServer),
		LanguageCode:    config.Language(config.ScopeASR, defLanguage),
		Alternatives:    defAlt,
		MaxMsgLen:       defMaxMsgLen,
		BoostedLMScore:  defBoostScore,
		TimeoutSec:      defTimeout,
		DiarMaxSpeakers: 0,
		StartHistory:    -1,
		StartThreshold:  -1,
		StopHistory:     -1,
		StopThreshold:   -1,
		StopHistoryEOU:  -1,
		StopThreshEOU:   -1,
		Punctuation:     true,
	}
	o.FunctionID = config.FunctionID(config.ScopeASR)
	o.APIKey = config.APIKey()

	var files []string
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "--" {
			files = append(files, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "--") {
			files = append(files, a)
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

		// next() returns the value that follows a flag that does not use "=".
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
		case "input-file":
			v, err := next()
			if err != nil {
				return nil, err
			}
			files = append(files, v)
		case "function-id":
			v, err := next()
			if err != nil {
				return nil, err
			}
			o.FunctionID = v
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
		case "model-name", "model":
			v, err := next()
			if err != nil {
				return nil, err
			}
			o.ModelName = v
		case "max-alternatives", "alternatives":
			v, err := next()
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return nil, fmt.Errorf("--%s expects a positive integer, got %q", name, v)
			}
			o.Alternatives = n
		case "punctuation", "automatic-punctuation":
			if err := setBool(&o.Punctuation, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "no-punctuation":
			o.Punctuation = false
		case "word-time-offsets":
			if err := setBool(&o.WordTimeOffsets, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "profanity-filter":
			if err := setBool(&o.ProfanityFilter, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "verbatim":
			if err := setBool(&o.Verbatim, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "diarization", "speaker-diarization":
			if err := setBool(&o.Diarization, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "diarization-max-speakers":
			v, err := next()
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("--%s expects a non-negative integer, got %q", name, v)
			}
			o.DiarMaxSpeakers = n
		case "boosted-lm-words", "boost":
			v, err := next()
			if err != nil {
				return nil, err
			}
			o.BoostedLMWords = append(o.BoostedLMWords, splitWords(v)...)
		case "boosted-lm-score":
			v, err := next()
			if err != nil {
				return nil, err
			}
			f, err := strconv.ParseFloat(v, 32)
			if err != nil {
				return nil, fmt.Errorf("--%s expects a number, got %q", name, v)
			}
			o.BoostedLMScore = float32(f)
			o.boostScoreSet = true
		case "start-history":
			v, err := next()
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(v)
			if err != nil {
				return nil, err
			}
			o.StartHistory = n
		case "start-threshold":
			v, err := next()
			if err != nil {
				return nil, err
			}
			f, err := strconv.ParseFloat(v, 32)
			if err != nil {
				return nil, err
			}
			o.StartThreshold = float32(f)
		case "stop-history":
			v, err := next()
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(v)
			if err != nil {
				return nil, err
			}
			o.StopHistory = n
		case "stop-threshold":
			v, err := next()
			if err != nil {
				return nil, err
			}
			f, err := strconv.ParseFloat(v, 32)
			if err != nil {
				return nil, err
			}
			o.StopThreshold = float32(f)
		case "stop-history-eou":
			v, err := next()
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(v)
			if err != nil {
				return nil, err
			}
			o.StopHistoryEOU = n
		case "stop-threshold-eou":
			v, err := next()
			if err != nil {
				return nil, err
			}
			f, err := strconv.ParseFloat(v, 32)
			if err != nil {
				return nil, err
			}
			o.StopThreshEOU = float32(f)
		case "custom-configuration":
			v, err := next()
			if err != nil {
				return nil, err
			}
			cc, err := parseCustomConfig(v)
			if err != nil {
				return nil, err
			}
			if o.CustomConfig == nil {
				o.CustomConfig = map[string]string{}
			}
			for k, val := range cc {
				o.CustomConfig[k] = val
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
		case "insecure":
			if err := setBool(&o.Insecure, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "plaintext":
			if err := setBool(&o.Plaintext, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "raw":
			if err := setBool(&o.Raw, name, hasInline, inline); err != nil {
				return nil, err
			}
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
			return nil, fmt.Errorf("unknown flag --%s (run 'transcribe --help')", name)
		}
		i++
	}

	o.InputFiles = files
	return o, nil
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

func splitWords(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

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

// validate checks required inputs before any network work starts.
func (o *Options) validate() error {
	if o.Help || o.Version {
		return nil
	}
	if len(o.InputFiles) == 0 {
		return fmt.Errorf("no input file given (see 'transcribe --help')")
	}
	if o.FunctionID == "" {
		return config.Err("NVCF function ID not set", "NVCF_ASR_FUNCTION_ID", "--function-id")
	}
	if o.APIKey == "" {
		return config.Err("NGC API key not set", "NVCF_API_KEY", "--api-key")
	}
	if o.APIKey != "" && !strings.HasPrefix(o.APIKey, "nvapi-") {
		return fmt.Errorf("NGC_API_KEY should start with 'nvapi-'")
	}
	return nil
}
