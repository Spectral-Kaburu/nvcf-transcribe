package groq

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNewClientDefaults(t *testing.T) {
	client := NewClient("secret", "", 0)
	if client.baseURL != DefaultBaseURL {
		t.Fatalf("base URL = %q, want %q", client.baseURL, DefaultBaseURL)
	}
	if client.httpClient.Timeout != 10*time.Minute {
		t.Fatalf("timeout = %v, want 10m", client.httpClient.Timeout)
	}

	client = NewClient("secret", "http://example.test/", time.Second)
	if client.baseURL != "http://example.test" {
		t.Fatalf("trimmed base URL = %q", client.baseURL)
	}
	if client.httpClient.Timeout != time.Second {
		t.Fatalf("timeout = %v, want 1s", client.httpClient.Timeout)
	}
}

func TestTranscribeMultipartAndResponse(t *testing.T) {
	source := []byte{0x00, 0x01, 0x02, 0xff, 'm', '4', 'a'}
	path := filepath.Join(t.TempDir(), "clip.m4a")
	if err := os.WriteFile(path, source, 0o600); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/audio/transcriptions" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.Method != http.MethodPost {
			t.Errorf("method = %q", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("authorization = %q", got)
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse multipart: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		wantValues := map[string]string{
			"model":           "whisper-large-v3-turbo",
			"language":        "sw",
			"prompt":          "Habari, yako",
			"response_format": "verbose_json",
		}
		for key, want := range wantValues {
			if got := r.FormValue(key); got != want {
				t.Errorf("form %s = %q, want %q", key, got, want)
			}
		}
		if got, want := r.MultipartForm.Value["timestamp_granularities[]"], []string{"segment", "word"}; !reflect.DeepEqual(got, want) {
			t.Errorf("timestamp granularities = %#v, want %#v", got, want)
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Errorf("form file: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()
		if header.Filename != "clip.m4a" {
			t.Errorf("filename = %q", header.Filename)
		}
		gotSource, err := io.ReadAll(file)
		if err != nil {
			t.Errorf("read upload: %v", err)
		}
		if !reflect.DeepEqual(gotSource, source) {
			t.Errorf("upload = %v, want %v", gotSource, source)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"text":"Habari yako","language":"swahili","duration":1.6,"segments":[{"id":0,"start":0.25,"end":1.5,"text":"Habari yako","avg_logprob":-0.25,"compression_ratio":1.1,"no_speech_prob":0.01}],"words":[{"word":"Habari","start":0.5,"end":1.1}]}`)
	}))
	defer server.Close()

	got, err := NewClient("secret", server.URL, time.Second).Transcribe(context.Background(), TranscribeRequest{
		FilePath:       path,
		Model:          "whisper-large-v3-turbo",
		Language:       "sw",
		Prompt:         "Habari, yako",
		WordTimestamps: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "Habari yako" || got.Language != "swahili" || got.Duration != 1.6 {
		t.Fatalf("transcription = %#v", got)
	}
	if len(got.Segments) != 1 || got.Segments[0].AvgLogprob != -0.25 || got.Segments[0].CompressionRatio != 1.1 {
		t.Fatalf("segments = %#v", got.Segments)
	}
	if len(got.Words) != 1 || got.Words[0] != (TranscriptionWord{Word: "Habari", Start: 0.5, End: 1.1}) {
		t.Fatalf("words = %#v", got.Words)
	}
}

func TestTranscribeOmitsOptionalFieldsAndAllowsEmptyText(t *testing.T) {
	path := filepath.Join(t.TempDir(), "silence.wav")
	if err := os.WriteFile(path, []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse multipart: %v", err)
		}
		for _, key := range []string{"language", "prompt"} {
			if _, ok := r.MultipartForm.Value[key]; ok {
				t.Errorf("unexpected %s field", key)
			}
		}
		if got, want := r.MultipartForm.Value["timestamp_granularities[]"], []string{"segment"}; !reflect.DeepEqual(got, want) {
			t.Errorf("timestamp granularities = %#v, want %#v", got, want)
		}
		fmt.Fprint(w, `{"text":""}`)
	}))
	defer server.Close()

	got, err := NewClient("secret", server.URL, time.Second).Transcribe(context.Background(), TranscribeRequest{
		FilePath: path,
		Model:    "whisper-large-v3",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "" || len(got.Segments) != 0 {
		t.Fatalf("transcription = %#v", got)
	}
}

func TestSpeechReturnsWAVVerbatim(t *testing.T) {
	wav := testWAV(80)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/audio/speech" || r.Method != http.MethodPost {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("authorization = %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("content type = %q", got)
		}
		if got := r.Header.Get("Accept"); got != "audio/wav" {
			t.Errorf("accept = %q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		want := map[string]any{
			"model":           "canopylabs/orpheus-v1-english",
			"input":           "Hello from Groq.",
			"voice":           "troy",
			"response_format": "wav",
		}
		if !reflect.DeepEqual(body, want) {
			t.Errorf("JSON body = %#v, want %#v", body, want)
		}
		w.Header().Set("Content-Type", "audio/wav; codec=pcm_s16le")
		_, _ = w.Write(wav)
	}))
	defer server.Close()

	got, err := NewClient("secret", server.URL+"/", time.Second).Speech(context.Background(), SpeechRequest{
		Model: "canopylabs/orpheus-v1-english",
		Voice: "troy",
		Input: "Hello from Groq.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, wav) {
		t.Fatalf("WAV bytes differ: got %d bytes, want %d", len(got), len(wav))
	}
}

func TestHTTPErrorExtractsGroqMessage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":{"message":"input exceeds 200 characters"}}`)
	}))
	defer server.Close()

	_, err := NewClient("not-in-error", server.URL, time.Second).Speech(context.Background(), SpeechRequest{})
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("error = %T %v, want *HTTPError", err, err)
	}
	if httpErr.StatusCode != http.StatusBadRequest || httpErr.Message != "input exceeds 200 characters" {
		t.Fatalf("HTTP error = %#v", httpErr)
	}
	if strings.Contains(err.Error(), "not-in-error") || strings.Contains(err.Error(), "Authorization") {
		t.Fatalf("error exposes credential details: %v", err)
	}
}

func TestHTTPErrorFallbackIsTrimmedAndBounded(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintf(w, "  %s  ", strings.Repeat("x", 70*1024))
	}))
	defer server.Close()

	_, err := NewClient("secret", server.URL, time.Second).Speech(context.Background(), SpeechRequest{})
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("error = %T %v", err, err)
	}
	if len(httpErr.Message) > 64*1024 {
		t.Fatalf("message length = %d, exceeds 64 KiB", len(httpErr.Message))
	}
	if strings.TrimSpace(httpErr.Message) != httpErr.Message {
		t.Fatal("fallback error was not trimmed")
	}
}

func TestClassifyError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want ErrorKind
	}{
		{name: "400", err: &HTTPError{StatusCode: 400}, want: ErrorRejected},
		{name: "401", err: &HTTPError{StatusCode: 401}, want: ErrorRejected},
		{name: "403", err: &HTTPError{StatusCode: 403}, want: ErrorRejected},
		{name: "404", err: &HTTPError{StatusCode: 404}, want: ErrorRejected},
		{name: "413", err: &HTTPError{StatusCode: 413}, want: ErrorRejected},
		{name: "422", err: &HTTPError{StatusCode: 422}, want: ErrorRejected},
		{name: "408", err: &HTTPError{StatusCode: 408}, want: ErrorUnavailable},
		{name: "429", err: &HTTPError{StatusCode: 429}, want: ErrorUnavailable},
		{name: "500", err: &HTTPError{StatusCode: 500}, want: ErrorUnavailable},
		{name: "503", err: &HTTPError{StatusCode: 503}, want: ErrorUnavailable},
		{name: "other HTTP status", err: &HTTPError{StatusCode: 418}, want: ErrorFailure},
		{name: "deadline", err: fmt.Errorf("request: %w", context.DeadlineExceeded), want: ErrorUnavailable},
		{name: "cancellation", err: context.Canceled, want: ErrorFailure},
		{name: "transport", err: &url.Error{Op: "Post", URL: "http://example.test", Err: errors.New("dial failed")}, want: ErrorUnavailable},
		{name: "local file inside transport error", err: &url.Error{Op: "Post", URL: "http://example.test", Err: &os.PathError{Op: "read", Path: "clip.m4a", Err: errors.New("read failed")}}, want: ErrorFailure},
		{name: "local file", err: &os.PathError{Op: "open", Path: "missing.m4a", Err: os.ErrNotExist}, want: ErrorFailure},
		{name: "other", err: errors.New("malformed response"), want: ErrorFailure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClassifyError(tt.err); got != tt.want {
				t.Fatalf("ClassifyError() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMalformedSuccessfulResponsesAreFailures(t *testing.T) {
	t.Run("transcription JSON", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{`)
		}))
		defer server.Close()
		path := filepath.Join(t.TempDir(), "clip.wav")
		if err := os.WriteFile(path, []byte("audio"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := NewClient("secret", server.URL, time.Second).Transcribe(context.Background(), TranscribeRequest{FilePath: path, Model: "model"})
		if err == nil || ClassifyError(err) != ErrorFailure {
			t.Fatalf("error = %v, classification = %v", err, ClassifyError(err))
		}
	})

	t.Run("header-only WAV", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(testWAV(44))
		}))
		defer server.Close()
		data, err := NewClient("secret", server.URL, time.Second).Speech(context.Background(), SpeechRequest{})
		if err == nil || ClassifyError(err) != ErrorFailure {
			t.Fatalf("data = %d bytes, error = %v, classification = %v", len(data), err, ClassifyError(err))
		}
	})

	t.Run("non-WAV body", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"error":{"message":"wrong success body"}}`))
		}))
		defer server.Close()
		_, err := NewClient("secret", server.URL, time.Second).Speech(context.Background(), SpeechRequest{})
		if err == nil || ClassifyError(err) != ErrorFailure {
			t.Fatalf("error = %v, classification = %v", err, ClassifyError(err))
		}
	})
}

func testWAV(size int) []byte {
	data := make([]byte, size)
	copy(data[0:4], "RIFF")
	copy(data[8:12], "WAVE")
	for i := 44; i < len(data); i++ {
		data[i] = byte(i)
	}
	return data
}
