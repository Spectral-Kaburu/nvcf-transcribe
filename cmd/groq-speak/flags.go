package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"nvcf-transcribe/internal/audio"
	"nvcf-transcribe/internal/config"
	"nvcf-transcribe/internal/groq"
)

const (
	defaultTTSModel = "canopylabs/orpheus-v1-english"
	defaultTimeout  = 600
	maxOrpheusRunes = 200
)

// Options is the fully resolved groq-speak configuration.
type Options struct {
	Text        string
	TextSet     bool
	TextFiles   []string
	TextFileSet bool

	APIKey    string
	Server    string
	Model     string
	VoiceName string

	Output        string
	Play          bool
	Player        string
	PlaybackSpeed float64
	Duck          bool
	DuckLevel     int
	RawStdout     bool
	ListVoices    bool
	JSON          bool
	Quiet         bool
	NoColor       bool
	TimeoutSec    int

	EnvFile string
	Help    bool
	Version bool
}

func parseArgs(args []string) (*Options, error) {
	o := &Options{
		Play:          true,
		Duck:          true,
		DuckLevel:     audio.DefDuckPercent,
		PlaybackSpeed: 1.0,
		TimeoutSec:    defaultTimeout,
	}
	var positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if len(arg) == 2 && strings.HasPrefix(arg, "-") {
			arg = "--" + arg[1:]
		}
		if !strings.HasPrefix(arg, "--") {
			positional = append(positional, arg)
			continue
		}
		name := strings.TrimPrefix(arg, "--")
		inline := ""
		hasInline := false
		if at := strings.IndexByte(name, '='); at >= 0 {
			inline = name[at+1:]
			name = name[:at]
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
			value, err := next()
			if err != nil {
				return nil, err
			}
			o.EnvFile = value
		case "text":
			value, err := next()
			if err != nil {
				return nil, err
			}
			o.Text = value
			o.TextSet = true
		case "text_file", "text-file":
			value, err := next()
			if err != nil {
				return nil, err
			}
			o.TextFiles = append(o.TextFiles, value)
			o.TextFileSet = true
		case "api-key":
			value, err := next()
			if err != nil {
				return nil, err
			}
			o.APIKey = value
		case "server":
			value, err := next()
			if err != nil {
				return nil, err
			}
			o.Server = value
		case "model":
			value, err := next()
			if err != nil {
				return nil, err
			}
			o.Model = value
		case "voice":
			value, err := next()
			if err != nil {
				return nil, err
			}
			o.VoiceName = value
		case "list-voices":
			o.ListVoices = true
		case "output", "o":
			value, err := next()
			if err != nil {
				return nil, err
			}
			o.Output = value
		case "stdout":
			if err := setBool(&o.RawStdout, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "no-play":
			o.Play = false
		case "player":
			value, err := next()
			if err != nil {
				return nil, err
			}
			o.Player = value
		case "playback-speed":
			value, err := next()
			if err != nil {
				return nil, err
			}
			speed, err := strconv.ParseFloat(value, 64)
			if err != nil || speed < 0.5 || speed > 2.0 {
				return nil, fmt.Errorf("--playback-speed expects a float in [0.5, 2.0], got %q", value)
			}
			o.PlaybackSpeed = speed
		case "duck":
			if err := setBool(&o.Duck, name, hasInline, inline); err != nil {
				return nil, err
			}
		case "no-duck":
			o.Duck = false
		case "duck-level":
			value, err := next()
			if err != nil {
				return nil, err
			}
			level, err := strconv.Atoi(value)
			if err != nil || level < 1 || level > 100 {
				return nil, fmt.Errorf("--duck-level expects a percent in [1, 100], got %q", value)
			}
			o.DuckLevel = level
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
			value, err := next()
			if err != nil {
				return nil, err
			}
			seconds, err := strconv.Atoi(value)
			if err != nil || seconds < 1 {
				return nil, fmt.Errorf("--timeout expects a positive number of seconds, got %q", value)
			}
			o.TimeoutSec = seconds
		default:
			return nil, fmt.Errorf("unknown flag --%s (run 'groq-speak --help')", name)
		}
	}
	if len(positional) > 0 && !o.TextFileSet {
		o.Text = strings.Join(positional, " ")
		o.TextSet = true
	}
	if o.TextFileSet {
		if err := o.applyFileText(); err != nil {
			return nil, err
		}
	}
	return o, nil
}

// applyFileText mirrors speak's line joining and file_id|text prefix handling.
func (o *Options) applyFileText() error {
	var parts []string
	for _, path := range o.TextFiles {
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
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
	value, err := strconv.ParseBool(inline)
	if err != nil {
		return fmt.Errorf("--%s expects true or false, got %q", name, inline)
	}
	*target = value
	return nil
}

func (o *Options) applyEnvDefaults() {
	if o.APIKey == "" {
		o.APIKey = config.LookupChain("", "GROQ_API_KEY")
	}
	if o.Server == "" {
		o.Server = config.LookupChain(groq.DefaultBaseURL, "GROQ_BASE_URL")
	}
	if o.Model == "" {
		o.Model = config.LookupChain(defaultTTSModel, "GROQ_TTS_MODEL")
	}
	if o.VoiceName == "" {
		o.VoiceName = config.LookupChain("", "GROQ_TTS_VOICE")
	}
	if o.VoiceName == "" {
		if catalog, ok := voiceCatalogs[o.Model]; ok {
			o.VoiceName = catalog.DefaultVoice
		}
	}
}

func (o *Options) validate() error {
	if o.Help || o.Version || o.ListVoices {
		return nil
	}
	if o.TextFileSet && o.TextSet {
		return fmt.Errorf("cannot provide both text and text_file at the same time")
	}
	if strings.TrimSpace(o.Text) == "" {
		return fmt.Errorf("no text given (pass text as arguments, --text, or --text_file; see 'groq-speak --help')")
	}
	if o.APIKey == "" {
		return config.Err("Groq API key not set", "GROQ_API_KEY", "--api-key")
	}
	if o.Model == "" {
		return fmt.Errorf("--model expects a non-empty model name")
	}
	if _, known := voiceCatalogs[o.Model]; !known && strings.TrimSpace(o.VoiceName) == "" {
		return fmt.Errorf("--voice or GROQ_TTS_VOICE is required for custom model %q", o.Model)
	}
	if _, known := voiceCatalogs[o.Model]; known && utf8.RuneCountInString(o.Text) > maxOrpheusRunes {
		return fmt.Errorf("input is %d runes; %s accepts at most %d runes", utf8.RuneCountInString(o.Text), o.Model, maxOrpheusRunes)
	}
	if o.JSON && o.RawStdout {
		return fmt.Errorf("--json and --stdout conflict: stdout cannot carry both JSON and WAV audio")
	}
	return nil
}
