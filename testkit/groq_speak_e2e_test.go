package testkit

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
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
)

type recordedGroqSpeechRequest struct {
	Body map[string]any
}

type groqSpeechFake struct {
	server   *httptest.Server
	status   int
	response []byte
	mu       sync.Mutex
	requests []recordedGroqSpeechRequest
}

func newGroqSpeechFake(t *testing.T, status int, response []byte) *groqSpeechFake {
	t.Helper()
	fake := &groqSpeechFake{status: status, response: response}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/audio/speech" {
			t.Errorf("speech path = %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode speech request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fake.mu.Lock()
		fake.requests = append(fake.requests, recordedGroqSpeechRequest{Body: body})
		fake.mu.Unlock()
		status := fake.status
		if status == 0 {
			status = http.StatusOK
		}
		if status == http.StatusOK {
			w.Header().Set("Content-Type", "audio/wav; codec=pcm_s16le")
		} else {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(status)
		_, _ = w.Write(fake.response)
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *groqSpeechFake) Requests() []recordedGroqSpeechRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recordedGroqSpeechRequest(nil), f.requests...)
}

func groqTestWAV() []byte {
	const samples = 160
	data := make([]byte, 44+samples*2)
	copy(data[0:4], "RIFF")
	binary.LittleEndian.PutUint32(data[4:8], uint32(len(data)-8))
	copy(data[8:12], "WAVE")
	copy(data[12:16], "fmt ")
	binary.LittleEndian.PutUint32(data[16:20], 16)
	binary.LittleEndian.PutUint16(data[20:22], 1)
	binary.LittleEndian.PutUint16(data[22:24], 1)
	binary.LittleEndian.PutUint32(data[24:28], 24000)
	binary.LittleEndian.PutUint32(data[28:32], 48000)
	binary.LittleEndian.PutUint16(data[32:34], 2)
	binary.LittleEndian.PutUint16(data[34:36], 16)
	copy(data[36:40], "data")
	binary.LittleEndian.PutUint32(data[40:44], samples*2)
	for i := 0; i < samples; i++ {
		binary.LittleEndian.PutUint16(data[44+i*2:], uint16(int16(i*101-8000)))
	}
	return data
}

func buildGroqSpeak(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "groq-speak")
	cmd := exec.Command("go", "build", "-o", bin, "../cmd/groq-speak")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build groq-speak: %v\n%s", err, out)
	}
	return bin
}

func groqSpeechEnvironment(addr, dir string) []string {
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

func runGroqSpeak(t *testing.T, bin, addr, dir string, args ...string) (string, string, int) {
	t.Helper()
	return runGroqSpeakWithEnv(t, bin, dir, groqSpeechEnvironment(addr, dir), args...)
}

func runGroqSpeakWithEnv(t *testing.T, bin, dir string, env []string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("run groq-speak: %v", err)
	}
	return stdout.String(), stderr.String(), code
}

func TestGroqSpeakWritesReturnedWAVVerbatim(t *testing.T) {
	wav := groqTestWAV()
	fake := newGroqSpeechFake(t, http.StatusOK, wav)
	bin := buildGroqSpeak(t)
	dir := t.TempDir()
	output := filepath.Join(dir, "out.wav")

	stdout, stderr, code := runGroqSpeak(t, bin, fake.server.URL, dir,
		"--no-play", "--output", output, "--json", "Hello from Groq.")
	if code != 0 {
		t.Fatalf("exit = %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	saved, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(saved, wav) {
		t.Fatalf("saved WAV differs: got %d bytes, want %d", len(saved), len(wav))
	}
	var result struct {
		OK   bool    `json:"ok"`
		File *string `json:"file"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode result JSON: %v", err)
	}
	if !result.OK || result.File == nil || *result.File != output {
		t.Errorf("result = %#v", result)
	}

	stdout, stderr, code = runGroqSpeak(t, bin, fake.server.URL, dir, "--stdout", "Hello from Groq.")
	if code != 0 {
		t.Fatalf("stdout exit = %d, stderr: %s", code, stderr)
	}
	if !bytes.Equal([]byte(stdout), wav) || bytes.Count([]byte(stdout), []byte("RIFF")) != 1 {
		t.Fatalf("stdout WAV differs or has nested headers: got %d bytes, RIFF count %d", len(stdout), bytes.Count([]byte(stdout), []byte("RIFF")))
	}

	requests := fake.Requests()
	if len(requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(requests))
	}
	for _, request := range requests {
		want := map[string]any{
			"model":           "canopylabs/orpheus-v1-english",
			"input":           "Hello from Groq.",
			"voice":           "hannah",
			"response_format": "wav",
		}
		if !reflect.DeepEqual(request.Body, want) {
			t.Errorf("request = %#v, want %#v", request.Body, want)
		}
	}
}

func TestGroqSpeakTTSBoundariesAndCustomModel(t *testing.T) {
	wav := groqTestWAV()
	fake := newGroqSpeechFake(t, http.StatusOK, wav)
	bin := buildGroqSpeak(t)
	dir := t.TempDir()
	output := filepath.Join(dir, "arabic.wav")

	_, stderr, code := runGroqSpeak(t, bin, fake.server.URL, dir,
		"--model", "canopylabs/orpheus-arabic-saudi", "--no-play", "--output", output,
		strings.Repeat("س", 200))
	if code != 0 {
		t.Fatalf("200-rune exit = %d, stderr: %s", code, stderr)
	}
	if got := len(fake.Requests()); got != 1 {
		t.Fatalf("requests after 200 runes = %d", got)
	}
	if got := fake.Requests()[0].Body["voice"]; got != "fahad" {
		t.Errorf("Arabic default voice = %v", got)
	}

	_, stderr, code = runGroqSpeak(t, bin, fake.server.URL, dir,
		"--model", "canopylabs/orpheus-arabic-saudi", "--no-play", strings.Repeat("س", 201))
	if code != 2 || len(fake.Requests()) != 1 {
		t.Fatalf("201-rune exit = %d, requests = %d, stderr = %s", code, len(fake.Requests()), stderr)
	}

	_, stderr, code = runGroqSpeak(t, bin, fake.server.URL, dir,
		"--model", "custom/model", "--no-play", "hello")
	if code != 2 || !strings.Contains(stderr, "--voice") || len(fake.Requests()) != 1 {
		t.Fatalf("custom model without voice: exit = %d, requests = %d, stderr = %s", code, len(fake.Requests()), stderr)
	}

	stdout, stderr, code := runGroqSpeak(t, bin, fake.server.URL, dir,
		"--model", "custom/model", "--voice", "custom-voice", "--stdout", strings.Repeat("x", 1000))
	if code != 0 || !bytes.Equal([]byte(stdout), wav) {
		t.Fatalf("custom model: exit = %d, stdout = %d bytes, stderr = %s", code, len(stdout), stderr)
	}
	requests := fake.Requests()
	if len(requests) != 2 || requests[1].Body["model"] != "custom/model" || requests[1].Body["voice"] != "custom-voice" {
		t.Fatalf("custom request = %#v", requests)
	}
}

func TestGroqSpeakListVoicesNeedsNoTextOrCredential(t *testing.T) {
	fake := newGroqSpeechFake(t, http.StatusOK, groqTestWAV())
	bin := buildGroqSpeak(t)
	dir := t.TempDir()
	env := groqSpeechEnvironment(fake.server.URL, dir)
	for i, entry := range env {
		if strings.HasPrefix(entry, "GROQ_API_KEY=") {
			env[i] = "GROQ_API_KEY="
		}
	}
	stdout, stderr, code := runGroqSpeakWithEnv(t, bin, dir, env, "--list-voices")
	if code != 0 {
		t.Fatalf("list exit = %d, stderr: %s", code, stderr)
	}
	var catalogs map[string]struct {
		Voices []string `json:"voices"`
	}
	if err := json.Unmarshal([]byte(stdout), &catalogs); err != nil {
		t.Fatalf("decode voice list: %v\n%s", err, stdout)
	}
	want := map[string][]string{
		"en":    {"autumn", "diana", "hannah", "austin", "daniel", "troy"},
		"ar-SA": {"abdullah", "fahad", "sultan", "lulwa", "noura", "aisha"},
	}
	if len(catalogs) != len(want) {
		t.Fatalf("catalogs = %#v", catalogs)
	}
	for language, voices := range want {
		if !reflect.DeepEqual(catalogs[language].Voices, voices) {
			t.Errorf("%s voices = %#v, want %#v", language, catalogs[language].Voices, voices)
		}
	}
	if got := len(fake.Requests()); got != 0 {
		t.Errorf("HTTP requests = %d, want 0", got)
	}

	_, stderr, code = runGroqSpeakWithEnv(t, bin, dir, env, "--model", "custom/model", "--list-voices")
	if code != 4 || !strings.Contains(stderr, "--voice") {
		t.Errorf("unknown catalog exit = %d, stderr = %s", code, stderr)
	}
}

func TestGroqSpeakFailureMapping(t *testing.T) {
	for _, tt := range []struct {
		name     string
		status   int
		response []byte
		wantCode int
	}{
		{name: "rejected", status: 400, response: []byte(`{"error":{"message":"bad input"}}`), wantCode: 4},
		{name: "rate limited", status: 429, response: []byte(`{"error":{"message":"slow down"}}`), wantCode: 3},
		{name: "header-only WAV", status: 200, response: groqTestWAV()[:44], wantCode: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := newGroqSpeechFake(t, tt.status, tt.response)
			bin := buildGroqSpeak(t)
			_, stderr, code := runGroqSpeak(t, bin, fake.server.URL, t.TempDir(), "--no-play", "hello")
			if code != tt.wantCode {
				t.Fatalf("exit = %d, want %d, stderr = %s", code, tt.wantCode, stderr)
			}
		})
	}

	t.Run("transport failure", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		addr := server.URL
		server.Close()
		bin := buildGroqSpeak(t)
		_, stderr, code := runGroqSpeak(t, bin, addr, t.TempDir(), "--timeout", "2", "--no-play", "hello")
		if code != 3 {
			t.Fatalf("exit = %d, want 3, stderr = %s", code, stderr)
		}
	})
}

func TestGroqSpeakValidationMakesNoRequests(t *testing.T) {
	fake := newGroqSpeechFake(t, http.StatusOK, groqTestWAV())
	var nvidiaRequests atomic.Int32
	nvidiaFake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nvidiaRequests.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer nvidiaFake.Close()
	bin := buildGroqSpeak(t)
	dir := t.TempDir()
	env := append(groqSpeechEnvironment(fake.server.URL, dir), "NVCF_SERVER="+nvidiaFake.URL)
	textFile := filepath.Join(dir, "text.txt")
	if err := os.WriteFile(textFile, []byte("file text"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--json", "--stdout", "hello"},
		{"--playback-speed", "3", "hello"},
		{"--duck-level", "0", "hello"},
		{"--text", "   "},
		{"--text", "explicit", "--text-file", textFile},
	} {
		_, stderr, code := runGroqSpeakWithEnv(t, bin, dir, env, args...)
		if code != 2 {
			t.Errorf("args %q: exit = %d, want 2, stderr = %s", args, code, stderr)
		}
	}

	for i, entry := range env {
		if strings.HasPrefix(entry, "GROQ_API_KEY=") {
			env[i] = "GROQ_API_KEY="
		}
	}
	_, stderr, code := runGroqSpeakWithEnv(t, bin, dir, env, "--no-play", "hello")
	if code != 2 || !strings.Contains(stderr, "GROQ_API_KEY") {
		t.Errorf("missing key exit = %d, stderr = %s", code, stderr)
	}
	if got := len(fake.Requests()); got != 0 {
		t.Fatalf("Groq HTTP requests = %d, want 0", got)
	}
	if got := nvidiaRequests.Load(); got != 0 {
		t.Fatalf("NVIDIA HTTP requests = %d, want 0", got)
	}
}

func TestGroqSpeakPlaybackFailurePreservesOutputAndDiagnostics(t *testing.T) {
	wav := groqTestWAV()
	fake := newGroqSpeechFake(t, http.StatusOK, wav)
	bin := buildGroqSpeak(t)
	dir := t.TempDir()
	playerDir := t.TempDir()
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	script := "#!" + shell + "\n" +
		"cat \"$1\" > \"$GROQ_SPEECH_CAPTURE\"\n" +
		"printf '%s' \"$1\" > \"$GROQ_SPEECH_TEMP_NAME\"\n" +
		"echo 'first player diagnostic' >&2\n" +
		"echo 'second player diagnostic' >&2\n" +
		"exit 1\n"
	if err := os.WriteFile(filepath.Join(playerDir, "paplay"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "saved.wav")
	capture := filepath.Join(dir, "played.wav")
	tempName := filepath.Join(dir, "temp-name.txt")
	env := append(groqSpeechEnvironment(fake.server.URL, dir),
		"PATH="+playerDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GROQ_SPEECH_CAPTURE="+capture,
		"GROQ_SPEECH_TEMP_NAME="+tempName,
	)
	stdout, stderr, code := runGroqSpeakWithEnv(t, bin, dir, env,
		"--player", "paplay", "--no-duck", "--output", output, "--json", "play me")
	if code != 1 {
		t.Fatalf("playback exit = %d, want 1\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	for _, path := range []string{output, capture} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(data, wav) {
			t.Errorf("%s differs from returned WAV", path)
		}
	}
	for _, diagnostic := range []string{"first player diagnostic", "second player diagnostic"} {
		if !strings.Contains(stderr, diagnostic) {
			t.Errorf("stderr missing %q:\n%s", diagnostic, stderr)
		}
	}
	name, err := os.ReadFile(tempName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(string(name)); !os.IsNotExist(err) {
		t.Errorf("temporary WAV %s was not removed", name)
	}
	var result struct {
		OK   bool    `json:"ok"`
		File *string `json:"file"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatal(err)
	}
	if result.OK || result.File == nil || *result.File != output {
		t.Errorf("failure JSON = %#v", result)
	}
}

func TestGroqSpeakOutputWriteFailure(t *testing.T) {
	fake := newGroqSpeechFake(t, http.StatusOK, groqTestWAV())
	bin := buildGroqSpeak(t)
	dir := t.TempDir()
	output := filepath.Join(dir, "missing", "out.wav")
	_, stderr, code := runGroqSpeak(t, bin, fake.server.URL, dir, "--no-play", "--output", output, "hello")
	if code != 1 || len(fake.Requests()) != 1 {
		t.Fatalf("write failure exit = %d, requests = %d, stderr = %s", code, len(fake.Requests()), stderr)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Errorf("unexpected output file: %v", err)
	}
}

func TestGroqSpeakHelpDocumentsPreviewConstraints(t *testing.T) {
	bin := buildGroqSpeak(t)
	dir := t.TempDir()
	env := groqSpeechEnvironment("http://groq.invalid", dir)
	stdout, stderr, code := runGroqSpeakWithEnv(t, bin, dir, env, "--help", "--no-color")
	if code != 0 {
		t.Fatalf("help exit = %d, stderr = %s", code, stderr)
	}
	for _, want := range []string{"canopylabs/orpheus-v1-english", "200 runes", "WAV", "GROQ_TTS_VOICE"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("help missing %q:\n%s", want, stdout)
		}
	}
}
