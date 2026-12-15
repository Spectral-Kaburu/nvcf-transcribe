package main

import (
	"fmt"
	"strconv"
	"strings"

	"nvcf-transcribe/internal/config"
	"nvcf-transcribe/internal/groq"
)

const (
	defaultASRModel = "whisper-large-v3-turbo"
	defaultLanguage = "en"
	defaultTimeout  = 600
)

// Options is the fully resolved groq-transcribe configuration.
type Options struct {
	InputFiles []string

	APIKey   string
	Server   string
	Model    string
	Language string
	Prompt   string

	BoostedLMWords  []string
	WordTimeOffsets bool
	JSON            bool
	Quiet           bool
	NoColor         bool
	TimeoutSec      int

	EnvFile string
	Help    bool
	Version bool
}

func parseArgs(args []string) (*Options, error) {
	o := &Options{TimeoutSec: defaultTimeout}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			o.InputFiles = append(o.InputFiles, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "--") {
			o.InputFiles = append(o.InputFiles, arg)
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
		case "model", "model-name":
			value, err := next()
			if err != nil {
				return nil, err
			}
			o.Model = value
		case "language", "language-code":
			value, err := next()
			if err != nil {
				return nil, err
			}
			o.Language = value
		case "prompt":
			value, err := next()
			if err != nil {
				return nil, err
			}
			o.Prompt = value
		case "boosted-lm-words", "boost":
			value, err := next()
			if err != nil {
				return nil, err
			}
			o.BoostedLMWords = append(o.BoostedLMWords, splitWords(value)...)
		case "word-time-offsets":
			if err := setBool(&o.WordTimeOffsets, name, hasInline, inline); err != nil {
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
			return nil, fmt.Errorf("unknown flag --%s (run 'groq-transcribe --help')", name)
		}
	}
	return o, nil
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

func splitWords(value string) []string {
	var words []string
	for _, word := range strings.Split(value, ",") {
		if word = strings.TrimSpace(word); word != "" {
			words = append(words, word)
		}
	}
	return words
}

func (o *Options) applyEnvDefaults() {
	if o.APIKey == "" {
		o.APIKey = config.LookupChain("", "GROQ_API_KEY")
	}
	if o.Server == "" {
		o.Server = config.LookupChain(groq.DefaultBaseURL, "GROQ_BASE_URL")
	}
	if o.Model == "" {
		o.Model = config.LookupChain(defaultASRModel, "GROQ_ASR_MODEL")
	}
	if o.Language == "" {
		o.Language = config.LookupChain(defaultLanguage, "GROQ_ASR_LANGUAGE")
	}
}

func normalizeLanguage(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.ReplaceAll(value, "_", "-")
	if value == "auto" || value == "" {
		return ""
	}
	if region := strings.IndexByte(value, '-'); region >= 0 {
		value = value[:region]
	}
	return value
}

func (o *Options) finalPrompt() string {
	prompt := strings.TrimSpace(o.Prompt)
	phrases := strings.Join(o.BoostedLMWords, ", ")
	if prompt != "" && phrases != "" {
		return prompt + " " + phrases
	}
	if prompt != "" {
		return prompt
	}
	return phrases
}

func (o *Options) validate() error {
	if o.Help || o.Version {
		return nil
	}
	if len(o.InputFiles) == 0 {
		return fmt.Errorf("no input file given (see 'groq-transcribe --help')")
	}
	if o.APIKey == "" {
		return config.Err("Groq API key not set", "GROQ_API_KEY", "--api-key")
	}
	if strings.TrimSpace(o.Model) == "" {
		return fmt.Errorf("--model expects a non-empty model name")
	}
	return nil
}
