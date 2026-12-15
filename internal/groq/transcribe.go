package groq

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
)

// TranscribeRequest describes one file upload.
type TranscribeRequest struct {
	FilePath       string
	Model          string
	Language       string // empty means omit for auto-detection
	Prompt         string // empty means omit
	WordTimestamps bool
}

// Transcription is Groq's verbose_json transcription response.
type Transcription struct {
	Text     string              `json:"text"`
	Language string              `json:"language"`
	Duration float64             `json:"duration"`
	Segments []Segment           `json:"segments"`
	Words    []TranscriptionWord `json:"words"`
}

// Segment is one provider timestamped passage.
type Segment struct {
	ID               int     `json:"id"`
	Start            float64 `json:"start"`
	End              float64 `json:"end"`
	Text             string  `json:"text"`
	AvgLogprob       float32 `json:"avg_logprob"`
	CompressionRatio float64 `json:"compression_ratio"`
	NoSpeechProb     float64 `json:"no_speech_prob"`
}

// TranscriptionWord is one provider word timestamp.
type TranscriptionWord struct {
	Word  string  `json:"word"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// Transcribe streams a local audio file to Groq as multipart form data.
func (c *Client) Transcribe(ctx context.Context, req TranscribeRequest) (*Transcription, error) {
	file, err := os.Open(req.FilePath)
	if err != nil {
		return nil, err
	}

	pipeReader, pipeWriter := io.Pipe()
	form := multipart.NewWriter(pipeWriter)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/audio/transcriptions", pipeReader)
	if err != nil {
		_ = file.Close()
		_ = pipeReader.Close()
		_ = pipeWriter.Close()
		return nil, err
	}
	c.setHeaders(httpReq)
	httpReq.Header.Set("Content-Type", form.FormDataContentType())

	uploadDone := make(chan error, 1)
	go func() {
		writeErr := writeTranscriptionForm(form, file, req)
		if closeErr := form.Close(); writeErr == nil {
			writeErr = closeErr
		}
		if closeErr := file.Close(); writeErr == nil {
			writeErr = closeErr
		}
		_ = pipeWriter.CloseWithError(writeErr)
		uploadDone <- writeErr
	}()

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		_ = pipeReader.CloseWithError(err)
		<-uploadDone
		return nil, err
	}
	defer resp.Body.Close()
	uploadErr := <-uploadDone
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, decodeHTTPError(resp.StatusCode, resp.Body)
	}
	if uploadErr != nil {
		return nil, fmt.Errorf("groq: upload %s: %w", filepath.Base(req.FilePath), uploadErr)
	}

	var transcription Transcription
	if err := json.NewDecoder(resp.Body).Decode(&transcription); err != nil {
		return nil, fmt.Errorf("groq: decode transcription response: %w", err)
	}
	return &transcription, nil
}

func writeTranscriptionForm(form *multipart.Writer, file *os.File, req TranscribeRequest) error {
	fields := [][2]string{
		{"model", req.Model},
		{"response_format", "verbose_json"},
		{"timestamp_granularities[]", "segment"},
	}
	if req.Language != "" {
		fields = append(fields, [2]string{"language", req.Language})
	}
	if req.Prompt != "" {
		fields = append(fields, [2]string{"prompt", req.Prompt})
	}
	if req.WordTimestamps {
		fields = append(fields, [2]string{"timestamp_granularities[]", "word"})
	}
	for _, field := range fields {
		if err := form.WriteField(field[0], field[1]); err != nil {
			return err
		}
	}
	part, err := form.CreateFormFile("file", filepath.Base(req.FilePath))
	if err != nil {
		return err
	}
	_, err = io.Copy(part, file)
	return err
}
