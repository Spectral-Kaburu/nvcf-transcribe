package testkit

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"nvcf-transcribe/internal/boost"
)

type recordedGroqASRRequest struct {
	Values   map[string][]string
	Filename string
	Source   []byte
}

type groqASRResponse struct {
	Status int
	Body   string
}

type groqASRFake struct {
	server    *httptest.Server
	responses []groqASRResponse
	mu        sync.Mutex
	requests  []recordedGroqASRRequest
}

func newGroqASRFake(t *testing.T, responses ...groqASRResponse) *groqASRFake {
	t.Helper()
	fake := &groqASRFake{responses: responses}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/audio/transcriptions" {
			t.Errorf("ASR path = %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse multipart: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer r.MultipartForm.RemoveAll()
		values := make(map[string][]string, len(r.MultipartForm.Value))
		for key, value := range r.MultipartForm.Value {
			values[key] = append([]string(nil), value...)
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Errorf("uploaded file: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		source, readErr := io.ReadAll(file)
		_ = file.Close()
		if readErr != nil {
			t.Errorf("read uploaded file: %v", readErr)
		}

		fake.mu.Lock()
		index := len(fake.requests)
		fake.requests = append(fake.requests, recordedGroqASRRequest{Values: values, Filename: header.Filename, Source: source})
		fake.mu.Unlock()
		if index >= len(fake.responses) {
			t.Errorf("unexpected extra ASR request %d", index+1)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		response := fake.responses[index]
		if response.Status == 0 {
			response.Status = http.StatusOK
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(response.Status)
		_, _ = io.WriteString(w, response.Body)
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *groqASRFake) Requests() []recordedGroqASRRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recordedGroqASRRequest(nil), f.requests...)
}

func buildGroqTranscribe(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "groq-transcribe")
	cmd := exec.Command("go", "build", "-o", bin, "../cmd/groq-transcribe")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build groq-transcribe: %v\n%s", err, out)
	}
	return bin
}

var groqEnvironmentKeys = []string{
	"GROQ_API_KEY", "GROQ_BASE_URL", "GROQ_ASR_MODEL", "GROQ_ASR_LANGUAGE", "GROQ_TTS_MODEL", "GROQ_TTS_VOICE",
}

func cleanGroqEnvironment() []string {
	env := make([]string, 0, len(os.Environ())+8)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		blocked := false
		for _, groqKey := range groqEnvironmentKeys {
			if key == groqKey {
				blocked = true
				break
			}
		}
		if !blocked {
			env = append(env, entry)
		}
	}
	return env
}

func groqTranscribeEnvironment(addr, dir string) []string {
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		panic(err)
	}
	return append(cleanGroqEnvironment(),
		"GROQ_API_KEY=fake-groq-key",
		"GROQ_BASE_URL="+addr,
		"HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(dir, ".config"),
		"NO_COLOR=1",
	)
}

func runGroqTranscribe(t *testing.T, bin, addr, dir string, args ...string) (string, string, int) {
	t.Helper()
	return runGroqTranscribeWithEnv(t, bin, dir, groqTranscribeEnvironment(addr, dir), args...)
}

func runGroqTranscribeWithEnv(t *testing.T, bin, dir string, env []string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("run groq-transcribe: %v", err)
	}
	return stdout.String(), stderr.String(), code
}

func writeGroqAudioFixture(t *testing.T, dir, name string, source []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, source, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGroqTranscribeSwahiliM4A(t *testing.T) {
	fake := newGroqASRFake(t, groqASRResponse{Body: `{"text":"Habari yako","language":"swahili","duration":1.6,"segments":[{"id":0,"start":0.25,"end":1.5,"text":"Habari yako","avg_logprob":-0.25,"compression_ratio":1.1,"no_speech_prob":0.01}],"words":[{"word":"Habari","start":0.5,"end":1.1}]}`})
	bin := buildGroqTranscribe(t)
	dir := t.TempDir()
	source := []byte{0x00, 0x00, 0x00, 0x20, 'f', 't', 'y', 'p', 0xff}
	input := writeGroqAudioFixture(t, dir, "clip.m4a", source)

	stdout, stderr, code := runGroqTranscribe(t, bin, fake.server.URL, dir,
		"--language", "sw-KE", "--word-time-offsets", "--json", input)
	if code != 0 {
		t.Fatalf("exit = %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	requests := fake.Requests()
	if len(requests) != 1 {
		t.Fatalf("requests = %d, want 1", len(requests))
	}
	request := requests[0]
	if got := request.Values["model"]; !reflect.DeepEqual(got, []string{"whisper-large-v3-turbo"}) {
		t.Errorf("model = %#v", got)
	}
	if got := request.Values["language"]; !reflect.DeepEqual(got, []string{"sw"}) {
		t.Errorf("language = %#v", got)
	}
	if request.Filename != "clip.m4a" || !reflect.DeepEqual(request.Source, source) {
		t.Errorf("upload = %q %v, want exact source %v", request.Filename, request.Source, source)
	}

	var doc struct {
		File       string `json:"file"`
		Transcript string `json:"transcript"`
		Passages   []struct {
			Transcript string  `json:"transcript"`
			Confidence float64 `json:"confidence"`
			Channel    int     `json:"channel_tag"`
			AudioProc  float64 `json:"audio_processed"`
			Words      []struct {
				Word       string  `json:"word"`
				StartMS    int     `json:"start_ms"`
				EndMS      int     `json:"end_ms"`
				Confidence float64 `json:"confidence"`
			} `json:"words"`
		} `json:"passages"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("decode JSON: %v\nstdout:\n%s", err, stdout)
	}
	if doc.File != input || doc.Transcript != "Habari yako" || len(doc.Passages) != 1 {
		t.Fatalf("document = %#v", doc)
	}
	passage := doc.Passages[0]
	if passage.Transcript != "Habari yako" || passage.Confidence != -0.25 || passage.Channel != 1 || passage.AudioProc != 1.6 {
		t.Errorf("passage = %#v", passage)
	}
	if len(passage.Words) != 1 || passage.Words[0].Word != "Habari" || passage.Words[0].StartMS != 500 || passage.Words[0].EndMS != 1100 || passage.Words[0].Confidence != 0 {
		t.Errorf("words = %#v", passage.Words)
	}
}

func TestGroqTranscribeModelOverrideAndAutoLanguage(t *testing.T) {
	fake := newGroqASRFake(t,
		groqASRResponse{Body: `{"text":"first"}`},
		groqASRResponse{Body: `{"text":"second"}`},
	)
	bin := buildGroqTranscribe(t)
	dir := t.TempDir()
	input := writeGroqAudioFixture(t, dir, "clip.wav", []byte("fake audio"))

	_, stderr, code := runGroqTranscribe(t, bin, fake.server.URL, dir,
		"--model", "whisper-large-v3", "--language", "auto", "--quiet", input)
	if code != 0 {
		t.Fatalf("override exit = %d, stderr: %s", code, stderr)
	}
	_, stderr, code = runGroqTranscribe(t, bin, fake.server.URL, dir,
		"--model-name", "future-model", "--language-code", "sw_KE", "--quiet", input)
	if code != 0 {
		t.Fatalf("alias exit = %d, stderr: %s", code, stderr)
	}
	requests := fake.Requests()
	if len(requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(requests))
	}
	if got := requests[0].Values["model"]; !reflect.DeepEqual(got, []string{"whisper-large-v3"}) {
		t.Errorf("override model = %#v", got)
	}
	if _, ok := requests[0].Values["language"]; ok {
		t.Errorf("auto language was sent: %#v", requests[0].Values["language"])
	}
	if got := requests[1].Values["model"]; !reflect.DeepEqual(got, []string{"future-model"}) {
		t.Errorf("alias model = %#v", got)
	}
	if got := requests[1].Values["language"]; !reflect.DeepEqual(got, []string{"sw"}) {
		t.Errorf("alias language = %#v", got)
	}
}

func TestGroqTranscribePromptCompatibility(t *testing.T) {
	fake := newGroqASRFake(t, groqASRResponse{Body: `{"text":"ok"}`})
	bin := buildGroqTranscribe(t)
	dir := t.TempDir()
	input := writeGroqAudioFixture(t, dir, "clip.mp3", []byte("mp3"))
	if err := boost.Save(filepath.Join(dir, ".config", "spectrestt", "boost_words.json"), map[string]int{"z stored": 50, "a stored": 2}); err != nil {
		t.Fatal(err)
	}

	_, stderr, code := runGroqTranscribe(t, bin, fake.server.URL, dir,
		"--prompt", "Habari",
		"--boost", "z explicit, a explicit",
		"--boosted-lm-words", "second explicit",
		"--quiet", input)
	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, stderr)
	}
	request := fake.Requests()[0]
	want := "Habari z explicit, a explicit, second explicit, a stored, z stored"
	if got := request.Values["prompt"]; !reflect.DeepEqual(got, []string{want}) {
		t.Fatalf("prompt = %#v, want %q", got, want)
	}
	for key := range request.Values {
		if strings.Contains(strings.ToLower(key), "score") || strings.Contains(strings.ToLower(key), "boost") {
			t.Errorf("unexpected boost/score form field %q", key)
		}
	}
}

func TestGroqTranscribeBatchContinuesRejectedAndStopsUnavailable(t *testing.T) {
	t.Run("continue after rejection", func(t *testing.T) {
		fake := newGroqASRFake(t,
			groqASRResponse{Status: 400, Body: `{"error":{"message":"bad first file"}}`},
			groqASRResponse{Body: `{"text":"preserved"}`},
		)
		bin := buildGroqTranscribe(t)
		dir := t.TempDir()
		first := writeGroqAudioFixture(t, dir, "first.wav", []byte("first"))
		second := writeGroqAudioFixture(t, dir, "second.wav", []byte("second"))
		stdout, stderr, code := runGroqTranscribe(t, bin, fake.server.URL, dir, "--quiet", first, second)
		if code != 4 || len(fake.Requests()) != 2 || stdout != "preserved\n" {
			t.Fatalf("exit = %d, requests = %d, stdout = %q, stderr = %s", code, len(fake.Requests()), stdout, stderr)
		}
	})

	t.Run("stop when unavailable", func(t *testing.T) {
		fake := newGroqASRFake(t, groqASRResponse{Status: 429, Body: `{"error":{"message":"rate limited"}}`})
		bin := buildGroqTranscribe(t)
		dir := t.TempDir()
		first := writeGroqAudioFixture(t, dir, "first.wav", []byte("first"))
		second := writeGroqAudioFixture(t, dir, "second.wav", []byte("second"))
		_, stderr, code := runGroqTranscribe(t, bin, fake.server.URL, dir, "--quiet", first, second)
		if code != 3 || len(fake.Requests()) != 1 {
			t.Fatalf("exit = %d, requests = %d, stderr = %s", code, len(fake.Requests()), stderr)
		}
	})
}

func TestGroqTranscribeFailureMapping(t *testing.T) {
	for _, tt := range []struct {
		name     string
		response groqASRResponse
		wantCode int
	}{
		{name: "rejected", response: groqASRResponse{Status: 400, Body: `{"error":{"message":"bad input"}}`}, wantCode: 4},
		{name: "rate limited", response: groqASRResponse{Status: 429, Body: `{"error":{"message":"slow down"}}`}, wantCode: 3},
		{name: "malformed successful JSON", response: groqASRResponse{Body: `{`}, wantCode: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := newGroqASRFake(t, tt.response)
			bin := buildGroqTranscribe(t)
			dir := t.TempDir()
			input := writeGroqAudioFixture(t, dir, "clip.ogg", []byte("audio"))
			_, stderr, code := runGroqTranscribe(t, bin, fake.server.URL, dir, "--quiet", input)
			if code != tt.wantCode {
				t.Fatalf("exit = %d, want %d, stderr = %s", code, tt.wantCode, stderr)
			}
		})
	}

	t.Run("transport failure", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		addr := server.URL
		server.Close()
		bin := buildGroqTranscribe(t)
		dir := t.TempDir()
		input := writeGroqAudioFixture(t, dir, "clip.webm", []byte("audio"))
		_, stderr, code := runGroqTranscribe(t, bin, addr, dir, "--timeout", "2", "--quiet", input)
		if code != 3 {
			t.Fatalf("exit = %d, want 3, stderr = %s", code, stderr)
		}
	})
}

func TestGroqTranscribeValidationMakesNoProviderRequest(t *testing.T) {
	groqFake := newGroqASRFake(t, groqASRResponse{Body: `{"text":"unexpected"}`})
	var nvidiaRequests atomic.Int32
	nvidiaFake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nvidiaRequests.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer nvidiaFake.Close()
	bin := buildGroqTranscribe(t)

	t.Run("missing API key", func(t *testing.T) {
		dir := t.TempDir()
		input := writeGroqAudioFixture(t, dir, "clip.wav", []byte("audio"))
		env := groqTranscribeEnvironment(groqFake.server.URL, dir)
		filtered := env[:0]
		for _, entry := range env {
			if !strings.HasPrefix(entry, "GROQ_API_KEY=") {
				filtered = append(filtered, entry)
			}
		}
		env = append(filtered, "GROQ_API_KEY=", "NVCF_SERVER="+nvidiaFake.URL)
		_, stderr, code := runGroqTranscribeWithEnv(t, bin, dir, env, "--quiet", input)
		if code != 2 || !strings.Contains(stderr, "GROQ_API_KEY") {
			t.Fatalf("exit = %d, stderr = %s", code, stderr)
		}
	})

	t.Run("unsupported extension", func(t *testing.T) {
		dir := t.TempDir()
		input := writeGroqAudioFixture(t, dir, "clip.txt", []byte("not audio"))
		env := append(groqTranscribeEnvironment(groqFake.server.URL, dir), "NVCF_SERVER="+nvidiaFake.URL)
		_, stderr, code := runGroqTranscribeWithEnv(t, bin, dir, env, "--quiet", input)
		if code != 2 || !strings.Contains(stderr, "unsupported") {
			t.Fatalf("exit = %d, stderr = %s", code, stderr)
		}
	})

	if got := len(groqFake.Requests()); got != 0 {
		t.Errorf("Groq requests = %d, want 0", got)
	}
	if got := nvidiaRequests.Load(); got != 0 {
		t.Errorf("NVIDIA requests = %d, want 0", got)
	}
}

func TestGroqTranscribeHelpDocumentsKiswahiliAndProviderScore(t *testing.T) {
	bin := buildGroqTranscribe(t)
	dir := t.TempDir()
	env := groqTranscribeEnvironment("http://groq.invalid", dir)
	stdout, stderr, code := runGroqTranscribeWithEnv(t, bin, dir, env, "--help", "--no-color")
	if code != 0 {
		t.Fatalf("help exit = %d, stderr = %s", code, stderr)
	}
	for _, want := range []string{"--language sw", "provider score", "GROQ_ASR_MODEL"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("help missing %q:\n%s", want, stdout)
		}
	}
}
