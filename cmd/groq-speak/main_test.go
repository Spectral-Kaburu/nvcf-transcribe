package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestVoiceCatalogMatchesDocumentedOrder(t *testing.T) {
	english := voiceCatalogs["canopylabs/orpheus-v1-english"]
	if english.Language != "en" || english.DefaultVoice != "hannah" {
		t.Fatalf("English catalog = %#v", english)
	}
	if want := []string{"autumn", "diana", "hannah", "austin", "daniel", "troy"}; !reflect.DeepEqual(english.Voices, want) {
		t.Errorf("English voices = %#v, want %#v", english.Voices, want)
	}
	arabic := voiceCatalogs["canopylabs/orpheus-arabic-saudi"]
	if arabic.Language != "ar-SA" || arabic.DefaultVoice != "fahad" {
		t.Fatalf("Arabic catalog = %#v", arabic)
	}
	if want := []string{"abdullah", "fahad", "sultan", "lulwa", "noura", "aisha"}; !reflect.DeepEqual(arabic.Voices, want) {
		t.Errorf("Arabic voices = %#v, want %#v", arabic.Voices, want)
	}
}

func TestTextFileAndPositionalJoining(t *testing.T) {
	path := filepath.Join(t.TempDir(), "script.txt")
	if err := os.WriteFile(path, []byte("first|Hello\n\n second|world \nplain line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	o, err := parseArgs([]string{"--text-file", path})
	if err != nil {
		t.Fatal(err)
	}
	if o.Text != "Hello world plain line" || !o.TextFileSet || o.TextSet {
		t.Fatalf("file text options = %#v", o)
	}

	o, err = parseArgs([]string{"Hello", "from", "Groq"})
	if err != nil {
		t.Fatal(err)
	}
	if o.Text != "Hello from Groq" || !o.TextSet {
		t.Fatalf("positional options = %#v", o)
	}
}

func TestValidateTextAndOutputConflicts(t *testing.T) {
	base := Options{
		APIKey:    "fake",
		Model:     "canopylabs/orpheus-v1-english",
		VoiceName: "troy",
		Text:      "hello",
	}
	tests := []struct {
		name   string
		mutate func(*Options)
	}{
		{name: "blank text", mutate: func(o *Options) { o.Text = " \n" }},
		{name: "text and file", mutate: func(o *Options) { o.TextSet = true; o.TextFileSet = true }},
		{name: "JSON audio conflict", mutate: func(o *Options) { o.JSON = true; o.RawStdout = true }},
		{name: "missing API key", mutate: func(o *Options) { o.APIKey = "" }},
		{name: "unknown model needs voice", mutate: func(o *Options) { o.Model = "custom/model"; o.VoiceName = "" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := base
			tt.mutate(&o)
			if err := o.validate(); err == nil {
				t.Fatal("validate unexpectedly succeeded")
			}
		})
	}
}

func TestKnownModelsAccept200RunesAndReject201(t *testing.T) {
	for _, model := range []string{"canopylabs/orpheus-v1-english", "canopylabs/orpheus-arabic-saudi"} {
		o := Options{APIKey: "fake", Model: model, VoiceName: "explicit", Text: strings.Repeat("س", 200)}
		if err := o.validate(); err != nil {
			t.Errorf("200 runes for %s: %v", model, err)
		}
		o.Text += "س"
		if err := o.validate(); err == nil || !strings.Contains(err.Error(), "201") {
			t.Errorf("201 runes for %s: %v", model, err)
		}
	}
}

func TestCustomModelDefersRuneLimitButRequiresVoice(t *testing.T) {
	o := Options{APIKey: "fake", Model: "custom/model", VoiceName: "custom-voice", Text: strings.Repeat("س", 1000)}
	if err := o.validate(); err != nil {
		t.Fatalf("custom model with voice: %v", err)
	}
	o.VoiceName = ""
	if err := o.validate(); err == nil || !strings.Contains(err.Error(), "--voice") {
		t.Fatalf("custom model without voice: %v", err)
	}
}

func TestApplyEnvironmentDefaultsSelectsCatalogVoice(t *testing.T) {
	for _, key := range []string{"GROQ_API_KEY", "GROQ_BASE_URL", "GROQ_TTS_MODEL", "GROQ_TTS_VOICE"} {
		t.Setenv(key, "")
	}
	o := &Options{}
	o.applyEnvDefaults()
	if o.Model != "canopylabs/orpheus-v1-english" || o.VoiceName != "hannah" {
		t.Fatalf("defaults = model %q, voice %q", o.Model, o.VoiceName)
	}

	t.Setenv("GROQ_TTS_MODEL", "canopylabs/orpheus-arabic-saudi")
	t.Setenv("GROQ_TTS_VOICE", "aisha")
	o = &Options{}
	o.applyEnvDefaults()
	if o.Model != "canopylabs/orpheus-arabic-saudi" || o.VoiceName != "aisha" {
		t.Fatalf("environment = model %q, voice %q", o.Model, o.VoiceName)
	}
}
