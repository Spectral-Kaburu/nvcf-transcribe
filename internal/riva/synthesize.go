// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package riva

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
)

// TTSRequest describes one speech-synthesis request.
type TTSRequest struct {
	Text               string
	LanguageCode       string
	Encoding           AudioEncoding
	SampleRate         int32
	VoiceName          string
	CustomDictionary   map[string]string // grapheme -> phoneme, rendered as "k  v" pairs
	CustomConfig       map[string]string // free-form server-side options
	WordTimeOffsets    bool
	ZeroShotPromptPath string
	PromptEncoding     AudioEncoding
	ZeroShotQuality    int32
	ZeroShotTranscript string
}

// SynthResult is one synthesis response: audio bytes plus any metadata the
// service returns.
type SynthResult struct {
	Audio         []byte
	ProcessedTxt  string
	PredictedDurs []float32
	Words         []TTSWord
}

// TTSWord is one synthesized word with timing.
type TTSWord struct {
	Word    string
	StartMS int32
	EndMS   int32
}

// TTSClient performs speech synthesis against one Riva endpoint.
type TTSClient struct {
	conn *Connection
	tts  RivaSpeechSynthesisClient
}

func (c *TTSClient) stub() RivaSpeechSynthesisClient {
	if c.tts == nil {
		c.tts = NewRivaSpeechSynthesisClient(c.conn.conn)
	}
	return c.tts
}

// buildRequest converts options into a SynthesizeSpeechRequest. Zero-shot and
// custom-dictionary fields are only populated when set, so their absence does
// not send empty sub-messages.
func (r TTSRequest) buildRequest() (*SynthesizeSpeechRequest, error) {
	req := &SynthesizeSpeechRequest{
		Text:         r.Text,
		LanguageCode: r.LanguageCode,
		Encoding:     r.Encoding,
		SampleRateHz: r.SampleRate,
	}
	if r.VoiceName != "" {
		req.VoiceName = r.VoiceName
	}
	if r.WordTimeOffsets {
		req.EnableWordTimeOffsets = true
	}
	if r.ZeroShotPromptPath != "" {
		prompt, err := readFile(r.ZeroShotPromptPath)
		if err != nil {
			return nil, err
		}
		req.ZeroShotData = &ZeroShotData{
			AudioPrompt: prompt,
			Encoding:    r.PromptEncoding,
			Quality:     r.ZeroShotQuality,
			Transcript:  r.ZeroShotTranscript,
		}
	}
	for k, v := range r.CustomConfig {
		if req.CustomConfiguration == nil {
			req.CustomConfiguration = map[string]string{}
		}
		req.CustomConfiguration[k] = v
	}
	if len(r.CustomDictionary) > 0 {
		// The proto field is a single comma-joined string of "grapheme  phoneme"
		// pairs — see add_custom_dictionary_to_config in the Python client.
		pairs := make([]string, 0, len(r.CustomDictionary))
		for k, v := range r.CustomDictionary {
			pairs = append(pairs, k+"  "+v)
		}
		req.CustomDictionary = joinStrings(pairs, ",")
	}
	return req, nil
}

// Synthesize performs a one-shot synthesis and returns the whole audio payload.
func (c *TTSClient) Synthesize(ctx context.Context, req TTSRequest) (*SynthResult, error) {
	msg, err := req.buildRequest()
	if err != nil {
		return nil, err
	}
	ctx, cancel := c.conn.ContextWithMetadata(ctx)
	defer cancel()

	resp, err := c.stub().Synthesize(ctx, msg)
	if err != nil {
		return nil, fmt.Errorf("Synthesize: %w", err)
	}
	return synthResultFrom(resp), nil
}

// SynthesizeOnline streams audio chunks as they become available, calling sink
// once per chunk in order. It is used for long text where incremental playback
// matters; on error it returns what it got plus the error.
func (c *TTSClient) SynthesizeOnline(ctx context.Context, req TTSRequest, sink func(SynthResult) error) error {
	msg, err := req.buildRequest()
	if err != nil {
		return err
	}
	ctx, cancel := c.conn.ContextWithMetadata(ctx)
	defer cancel()

	stream, err := c.stub().SynthesizeOnline(ctx)
	if err != nil {
		return fmt.Errorf("SynthesizeOnline: %w", err)
	}
	if err := stream.Send(msg); err != nil && err != io.EOF {
		return fmt.Errorf("send: %w", err)
	}
	if err := stream.CloseSend(); err != nil {
		return fmt.Errorf("close send: %w", err)
	}
	for {
		resp, err := stream.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("recv: %w", err)
		}
		if sink != nil {
			if err := sink(*synthResultFrom(resp)); err != nil {
				return err
			}
		}
	}
}

// ListVoices returns the voices the endpoint offers, grouped by language code,
// exactly as talk.py's --list-voices prints them: each model's "voice_name"
// parameter combined with its comma-separated "subvoices". Keys are language
// codes; values are the full voice names, ordered as the server reports them.
func (c *TTSClient) ListVoices(ctx context.Context) (map[string][]string, error) {
	ctx, cancel := c.conn.ContextWithMetadata(ctx)
	defer cancel()

	resp, err := c.stub().GetRivaSynthesisConfig(ctx, &RivaSynthesisConfigRequest{})
	if err != nil {
		return nil, fmt.Errorf("GetRivaSynthesisConfig: %w", err)
	}
	models := map[string][]string{}
	for _, mc := range resp.GetModelConfig() {
		p := mc.GetParameters()
		lang := p["language_code"]
		if lang == "" {
			// talk.py uses the same key; a model without it yields no usable
			// name, so skip rather than inventing one.
			continue
		}
		voiceName := p["voice_name"]
		for _, sub := range strings.Split(p["subvoices"], ",") {
			sub = strings.TrimSpace(sub)
			if sub == "" {
				continue
			}
			// subvoices entries are "name:something"; only the name is used.
			name := strings.SplitN(sub, ":", 2)[0]
			models[lang] = append(models[lang], voiceName+"."+name)
		}
	}
	return models, nil
}

func synthResultFrom(resp *SynthesizeSpeechResponse) *SynthResult {
	r := &SynthResult{Audio: resp.GetAudio()}
	if meta := resp.GetMeta(); meta != nil {
		r.ProcessedTxt = meta.GetProcessedText()
		r.PredictedDurs = meta.GetPredictedDurations()
		for _, w := range meta.GetWords() {
			r.Words = append(r.Words, TTSWord{
				Word:    w.GetWord(),
				StartMS: w.GetStartTime(),
				EndMS:   w.GetEndTime(),
			})
		}
	}
	return r
}

// readFile loads a prompt file, expanding "~" the way the Python client does.
func readFile(path string) ([]byte, error) {
	if strings.HasPrefix(path, "~") {
		if home, err := os.UserHomeDir(); err == nil {
			path = home + path[1:]
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return data, nil
}

func joinStrings(parts []string, sep string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	var b strings.Builder
	for i, p := range parts {
		if i > 0 {
			b.WriteString(sep)
		}
		b.WriteString(p)
	}
	return b.String()
}
