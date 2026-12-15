// Package groq provides a small standard-library client for Groq audio APIs.
package groq

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const DefaultBaseURL = "https://api.groq.com/openai/v1"

// Client calls Groq's OpenAI-compatible audio endpoints.
type Client struct {
	apiKey     string
	baseURL    string
	httpClient *http.Client
}

// NewClient constructs a client. No request is retried automatically.
func NewClient(apiKey, baseURL string, timeout time.Duration) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	return &Client{
		apiKey:     apiKey,
		baseURL:    baseURL,
		httpClient: &http.Client{Timeout: timeout},
	}
}

// HTTPError is a non-2xx response from Groq.
type HTTPError struct {
	StatusCode int
	Message    string
}

func (e *HTTPError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("groq: HTTP %d", e.StatusCode)
	}
	return fmt.Sprintf("groq: HTTP %d: %s", e.StatusCode, e.Message)
}

// ErrorKind controls the command-line exit and batch continuation policy.
type ErrorKind uint8

const (
	ErrorFailure ErrorKind = iota
	ErrorRejected
	ErrorUnavailable
)

// ClassifyError separates permanent input/configuration failures from service
// availability failures. Path errors are checked first because net/http can
// wrap an upload read failure in a url.Error.
func ClassifyError(err error) ErrorKind {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return ErrorFailure
	}
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		switch httpErr.StatusCode {
		case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden,
			http.StatusNotFound, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
			return ErrorRejected
		case http.StatusRequestTimeout, http.StatusTooManyRequests:
			return ErrorUnavailable
		default:
			if httpErr.StatusCode >= 500 && httpErr.StatusCode <= 599 {
				return ErrorUnavailable
			}
			return ErrorFailure
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrorUnavailable
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return ErrorUnavailable
	}
	return ErrorFailure
}

func (c *Client) setHeaders(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
}

func decodeHTTPError(statusCode int, body io.Reader) *HTTPError {
	const maxErrorBody = 64 * 1024
	data, readErr := io.ReadAll(io.LimitReader(body, maxErrorBody))
	var payload struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	message := ""
	if json.Unmarshal(data, &payload) == nil {
		message = strings.TrimSpace(payload.Error.Message)
	}
	if message == "" {
		message = strings.TrimSpace(string(data))
	}
	if message == "" && readErr != nil {
		message = readErr.Error()
	}
	return &HTTPError{StatusCode: statusCode, Message: message}
}
