package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"nvcf-transcribe/internal/boost"
	"nvcf-transcribe/internal/groq"
)

func TestNormalizeLanguage(t *testing.T) {
	tests := map[string]string{
		"en":          "en",
		" sw-KE ":     "sw",
		"SW_KE":       "sw",
		"en-US":       "en",
		"auto":        "",
		" AUTO ":      "",
		"":            "",
		"   ":         "",
		"sw-ke-extra": "sw",
	}
	for input, want := range tests {
		if got := normalizeLanguage(input); got != want {
			t.Errorf("normalizeLanguage(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestEnvironmentDefaultsAndExplicitPrecedence(t *testing.T) {
	t.Setenv("GROQ_API_KEY", "environment-key")
	t.Setenv("GROQ_BASE_URL", "http://environment.test")
	t.Setenv("GROQ_ASR_MODEL", "environment-model")
	t.Setenv("GROQ_ASR_LANGUAGE", "sw-KE")

	o, err := parseArgs([]string{"--model", "explicit-model", "clip.m4a"})
	if err != nil {
		t.Fatal(err)
	}
	o.applyEnvDefaults()
	if o.APIKey != "environment-key" || o.Server != "http://environment.test" {
		t.Fatalf("environment connection defaults = %#v", o)
	}
	if o.Model != "explicit-model" {
		t.Fatalf("model = %q, explicit flag was overwritten", o.Model)
	}
	if o.Language != "sw-KE" {
		t.Fatalf("language = %q", o.Language)
	}
	if o.TimeoutSec != 600 {
		t.Fatalf("timeout = %d, want 600", o.TimeoutSec)
	}
}

func TestLiteralDefaults(t *testing.T) {
	for _, key := range []string{"GROQ_API_KEY", "GROQ_BASE_URL", "GROQ_ASR_MODEL", "GROQ_ASR_LANGUAGE"} {
		t.Setenv(key, "")
	}
	o, err := parseArgs(nil)
	if err != nil {
		t.Fatal(err)
	}
	o.applyEnvDefaults()
	if o.Server != groq.DefaultBaseURL || o.Model != "whisper-large-v3-turbo" || o.Language != "en" {
		t.Fatalf("defaults = server %q, model %q, language %q", o.Server, o.Model, o.Language)
	}
}

func TestPromptStartsExplicitThenSortedPersistentPhrases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "boost_words.json")
	if err := boost.Save(path, map[string]int{"z stored": 20, "a stored": 1}); err != nil {
		t.Fatal(err)
	}
	o := &Options{Prompt: "Habari", BoostedLMWords: []string{"z explicit", "a explicit"}}
	if err := o.applyPersistentBoost(path); err != nil {
		t.Fatal(err)
	}
	wantPhrases := []string{"z explicit", "a explicit", "a stored", "z stored"}
	if !reflect.DeepEqual(o.BoostedLMWords, wantPhrases) {
		t.Fatalf("phrases = %#v, want %#v", o.BoostedLMWords, wantPhrases)
	}
	if got, want := o.finalPrompt(), "Habari z explicit, a explicit, a stored, z stored"; got != want {
		t.Fatalf("prompt = %q, want %q", got, want)
	}
}

func TestFinalPromptOmissions(t *testing.T) {
	for _, o := range []*Options{{}, {Prompt: "context"}, {BoostedLMWords: []string{"one", "two"}}} {
		got := o.finalPrompt()
		switch {
		case o.Prompt == "" && len(o.BoostedLMWords) == 0 && got != "":
			t.Errorf("empty prompt = %q", got)
		case o.Prompt != "" && got != "context":
			t.Errorf("context prompt = %q", got)
		case len(o.BoostedLMWords) > 0 && got != "one, two":
			t.Errorf("boost prompt = %q", got)
		}
	}
}

func TestConvertTranscriptionAssignsEveryWordOnce(t *testing.T) {
	response := &groq.Transcription{
		Text:     "whole transcript",
		Duration: 3.25,
		Segments: []groq.Segment{
			{ID: 0, Start: 0, End: 1, Text: "first", AvgLogprob: -0.25},
			{ID: 1, Start: 1, End: 2, Text: "second", AvgLogprob: -0.5},
		},
		Words: []groq.TranscriptionWord{
			{Word: "before", Start: -0.1, End: 0},
			{Word: "first", Start: 0.5, End: 1.1},
			{Word: "second", Start: 1, End: 1.6},
			{Word: "after", Start: 2.5, End: 3},
		},
	}
	passages := convertTranscription(response, true)
	if len(passages) != 2 {
		t.Fatalf("passages = %d, want 2", len(passages))
	}
	if passages[0].Confidence != -0.25 || passages[0].Channel != 1 || passages[0].AudioProc != 3.25 {
		t.Fatalf("first passage = %#v", passages[0])
	}
	if got, want := []int{len(passages[0].Words), len(passages[1].Words)}, []int{2, 2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("word counts = %#v, want %#v", got, want)
	}
	if got := passages[0].Words[1]; got.StartMS != 500 || got.EndMS != 1100 || got.Confidence != 0 {
		t.Fatalf("rounded word = %#v", got)
	}
	if passages[1].Words[0].Word != "second" || passages[1].Words[1].Word != "after" {
		t.Fatalf("second passage words = %#v", passages[1].Words)
	}

	withoutWords := convertTranscription(response, false)
	if withoutWords[0].Words != nil || withoutWords[1].Words != nil {
		t.Fatal("words included without --word-time-offsets")
	}
}

func TestConvertTranscriptionWithoutSegmentsUsesTopLevelText(t *testing.T) {
	response := &groq.Transcription{
		Text:     "silence or unsegmented text",
		Duration: 1.5,
		Words:    []groq.TranscriptionWord{{Word: "word", Start: 0.25, End: 0.75}},
	}
	passages := convertTranscription(response, true)
	if len(passages) != 1 || passages[0].Transcript != response.Text || passages[0].Confidence != 0 {
		t.Fatalf("passages = %#v", passages)
	}
	if len(passages[0].Words) != 1 || passages[0].Words[0].StartMS != 250 || passages[0].Words[0].EndMS != 750 {
		t.Fatalf("words = %#v", passages[0].Words)
	}
}

func TestInspectInputsValidatesEveryPathAndExtension(t *testing.T) {
	dir := t.TempDir()
	valid := filepath.Join(dir, "clip.M4A")
	if err := os.WriteFile(valid, []byte("compressed audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := inspectInputs([]string{valid})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].size != int64(len("compressed audio")) {
		t.Fatalf("files = %#v", files)
	}

	invalid := filepath.Join(dir, "clip.txt")
	if err := os.WriteFile(invalid, []byte("not audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, paths := range [][]string{{valid, invalid}, {filepath.Join(dir, "missing.wav")}, {dir}} {
		if _, err := inspectInputs(paths); err == nil {
			t.Errorf("inspectInputs(%q) unexpectedly succeeded", paths)
		}
	}
}
