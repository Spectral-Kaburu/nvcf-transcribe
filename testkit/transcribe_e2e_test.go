// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package testkit

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"nvcf-transcribe/internal/audio"
	"nvcf-transcribe/internal/boost"
	"nvcf-transcribe/internal/riva"
)

// buildTranscribe compiles cmd/transcribe so tests exercise flag parsing,
// environment loading, gRPC requests, and output through the shipped binary.
func buildTranscribe(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "transcribe")
	cmd := exec.Command("go", "build", "-o", bin, "../cmd/transcribe")
	cmd.Dir = "."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build transcribe: %v\n%s", err, out)
	}
	return bin
}

// runTranscribe invokes the binary with env pointing at the local ASR server.
func runTranscribe(t *testing.T, bin, addr, dir string, args ...string) (string, string, int) {
	t.Helper()
	args = append([]string{"--plaintext"}, args...)
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"NVCF_ASR_FUNCTION_ID=local-test-fid",
		"NVCF_API_KEY=nvapi-local-test-key",
		"NVCF_SERVER="+addr,
		"XDG_CONFIG_HOME="+filepath.Join(dir, ".config"),
		"NO_COLOR=1",
	)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("run transcribe: %v", err)
	}
	return stdout.String(), stderr.String(), code
}

// setupTranscribeTest starts a fresh ASR server and writes a short mono PCM
// fixture. Every test therefore controls its own response and recorded requests.
func setupTranscribeTest(t *testing.T) (*ASRServer, string, string) {
	t.Helper()
	srv := &ASRServer{Results: []*riva.SpeechRecognitionResult{
		{
			ChannelTag:     1,
			AudioProcessed: 0.8,
			Alternatives: []*riva.SpeechRecognitionAlternative{
				{
					Transcript: "Kubernetes Riva",
					Confidence: 0.875,
					Words: []*riva.WordInfo{
						{Word: "Kubernetes", StartTime: 0, EndTime: 400, Confidence: 0.75},
						{Word: "Riva", StartTime: 400, EndTime: 800, Confidence: 0.8125},
					},
				},
			},
		},
	}}
	addr, stop, err := StartASRServer(srv)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)

	input := filepath.Join(t.TempDir(), "input.wav")
	if err := audio.WriteWAV(input, audio.WAVHeader{
		SampleRate:    16000,
		Channels:      1,
		BitsPerSample: 16,
	}, make([]byte, 3200)); err != nil {
		t.Fatalf("write input WAV: %v", err)
	}
	return srv, addr, input
}

func TestTranscribeSendsModelAndBoosting(t *testing.T) {
	srv, addr, input := setupTranscribeTest(t)
	transcribe := buildTranscribe(t)
	stdout, stderr, code := runTranscribe(t, transcribe, addr, filepath.Dir(input),
		"--model-name", "parakeet-test",
		"--boosted-lm-words", "Kubernetes",
		"--boosted-lm-words", "NVIDIA Riva",
		"--boosted-lm-score", "6.5",
		input,
	)
	if code != 0 {
		t.Fatalf("transcribe exited %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if len(srv.Requests) != 1 {
		t.Fatalf("received %d requests, want 1", len(srv.Requests))
	}
	cfg := srv.Requests[0].GetConfig()
	if got := cfg.GetModel(); got != "parakeet-test" {
		t.Errorf("model = %q, want %q", got, "parakeet-test")
	}
	contexts := cfg.GetSpeechContexts()
	if len(contexts) != 1 {
		t.Fatalf("received %d speech contexts, want 1", len(contexts))
	}
	wantPhrases := []string{"Kubernetes", "NVIDIA Riva"}
	if got := contexts[0].GetPhrases(); !reflect.DeepEqual(got, wantPhrases) {
		t.Errorf("boost phrases = %#v, want %#v", got, wantPhrases)
	}
	if got := contexts[0].GetBoost(); got != 6.5 {
		t.Errorf("boost = %v, want 6.5", got)
	}
}

func TestTranscribeLoadsPersistentBoosting(t *testing.T) {
	srv, addr, input := setupTranscribeTest(t)
	transcribe := buildTranscribe(t)
	dir := filepath.Dir(input)
	path := filepath.Join(dir, ".config", "spectrestt", "boost_words.json")
	if err := boost.Save(path, map[string]int{"nvidia riva": 30, "kubernetes": 20}); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := runTranscribe(t, transcribe, addr, dir, input)
	if code != 0 {
		t.Fatalf("transcribe exited %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if len(srv.Requests) != 1 {
		t.Fatalf("received %d requests, want 1", len(srv.Requests))
	}
	contexts := srv.Requests[0].GetConfig().GetSpeechContexts()
	if len(contexts) != 1 {
		t.Fatalf("received %d speech contexts, want 1", len(contexts))
	}
	wantPhrases := []string{"kubernetes", "nvidia riva"}
	if got := contexts[0].GetPhrases(); !reflect.DeepEqual(got, wantPhrases) {
		t.Errorf("boost phrases = %#v, want %#v", got, wantPhrases)
	}
	if got := contexts[0].GetBoost(); got != 30 {
		t.Errorf("boost = %v, want 30", got)
	}
}

func TestTranscribePrintsConfidence(t *testing.T) {
	_, addr, input := setupTranscribeTest(t)
	transcribe := buildTranscribe(t)
	stdout, stderr, code := runTranscribe(t, transcribe, addr, filepath.Dir(input),
		"--word-time-offsets", input,
	)
	if code != 0 {
		t.Fatalf("transcribe exited %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	for _, want := range []string{
		"Kubernetes Riva",
		"Confidence:    0.8750",
		"confidence=0.7500",
		"confidence=0.8125",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout missing %q:\n%s", want, stdout)
		}
	}

	stdout, stderr, code = runTranscribe(t, transcribe, addr, filepath.Dir(input), "--quiet", input)
	if code != 0 {
		t.Fatalf("quiet transcribe exited %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if stdout != "Kubernetes Riva\n" {
		t.Errorf("quiet stdout = %q, want %q", stdout, "Kubernetes Riva\n")
	}
}

func TestTranscribeJSONIncludesConfidence(t *testing.T) {
	_, addr, input := setupTranscribeTest(t)
	transcribe := buildTranscribe(t)
	stdout, stderr, code := runTranscribe(t, transcribe, addr, filepath.Dir(input), "--json", input)
	if code != 0 {
		t.Fatalf("transcribe exited %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	var doc struct {
		Passages []struct {
			Transcript string  `json:"transcript"`
			Confidence float32 `json:"confidence"`
		} `json:"passages"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("decode JSON output: %v\nstdout:\n%s", err, stdout)
	}
	if len(doc.Passages) != 1 {
		t.Fatalf("decoded %d passages, want 1", len(doc.Passages))
	}
	passage := doc.Passages[0]
	if passage.Transcript != "Kubernetes Riva" {
		t.Errorf("transcript = %q, want %q", passage.Transcript, "Kubernetes Riva")
	}
	if passage.Confidence != 0.875 {
		t.Errorf("confidence = %v, want 0.875", passage.Confidence)
	}
}
