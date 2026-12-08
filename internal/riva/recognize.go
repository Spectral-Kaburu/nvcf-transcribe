// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package riva

import (
	"context"
	"fmt"

	"nvcf-transcribe/internal/audio"
)

// ASRRequest describes one offline transcription request.
type ASRRequest struct {
	Audio            *audio.WAV
	LanguageCode     string
	ModelName        string
	MaxAlternatives  int32
	WordTimeOffsets  bool
	Punctuation      bool
	ProfanityFilter  bool
	Verbatim         bool
	BoostedLMWords   []string
	BoostedLMScore   float32
	Diarization      bool
	DiarMaxSpeakers  int32
	StartHistory     int32
	StartThreshold   float32
	StopHistory      int32
	StopThreshold    float32
	StopHistoryEOU   int32
	StopThresholdEOU float32
	CustomConfig     map[string]string
}

// buildConfig converts request options into a RecognitionConfig, adding word
// boosting and endpointing sub-messages only when their flags are set, matching
// add_word_boosting_to_config / add_endpoint_parameters_to_config in the Python
// client.
func (r ASRRequest) buildConfig() *RecognitionConfig {
	cfg := &RecognitionConfig{
		Encoding:                   AudioEncoding_LINEAR_PCM,
		SampleRateHertz:            int32(r.Audio.SampleRate()),
		LanguageCode:               r.LanguageCode,
		MaxAlternatives:            r.MaxAlternatives,
		ProfanityFilter:            r.ProfanityFilter,
		EnableWordTimeOffsets:      r.WordTimeOffsets,
		EnableAutomaticPunctuation: r.Punctuation,
		AudioChannelCount:          int32(r.Audio.Channels()),
		VerbatimTranscripts:        r.Verbatim,
		Model:                      r.ModelName,
	}
	// Diarization implies word time offsets in the Python client; mirror that so
	// speaker tags and timestamps arrive in the top alternative.
	if r.Diarization {
		cfg.EnableWordTimeOffsets = true
		cfg.DiarizationConfig = &SpeakerDiarizationConfig{
			EnableSpeakerDiarization: true,
			MaxSpeakerCount:          r.DiarMaxSpeakers,
		}
	}
	if len(r.BoostedLMWords) > 0 {
		cfg.SpeechContexts = append(cfg.SpeechContexts, &SpeechContext{
			Phrases: r.BoostedLMWords,
			Boost:   r.BoostedLMScore,
		})
	}
	if r.StartHistory >= 0 || r.StopHistory >= 0 || r.StopHistoryEOU >= 0 {
		ep := &EndpointingConfig{}
		if r.StartHistory >= 0 {
			ep.StartHistory = &r.StartHistory
		}
		if r.StartThreshold >= 0 {
			ep.StartThreshold = &r.StartThreshold
		}
		if r.StopHistory >= 0 {
			ep.StopHistory = &r.StopHistory
		}
		if r.StopThreshold >= 0 {
			ep.StopThreshold = &r.StopThreshold
		}
		if r.StopHistoryEOU >= 0 {
			ep.StopHistoryEou = &r.StopHistoryEOU
		}
		if r.StopThresholdEOU >= 0 {
			ep.StopThresholdEou = &r.StopThresholdEOU
		}
		cfg.EndpointingConfig = ep
	}
	for k, v := range r.CustomConfig {
		if cfg.CustomConfiguration == nil {
			cfg.CustomConfiguration = map[string]string{}
		}
		cfg.CustomConfiguration[k] = v
	}
	return cfg
}

// ASRClient performs offline speech recognition against one Riva endpoint.
type ASRClient struct {
	conn *Connection
	asr  RivaSpeechRecognitionClient
}

// stub lazily binds the generated client to the connection.
func (c *ASRClient) stub() RivaSpeechRecognitionClient {
	if c.asr == nil {
		c.asr = NewRivaSpeechRecognitionClient(c.conn.conn)
	}
	return c.asr
}

// Recognize performs a one-shot offline recognition for audio already loaded in
// memory. It returns the first alternative's transcript and the full word list.
func (c *ASRClient) Recognize(ctx context.Context, req ASRRequest) (*RecognizeResult, error) {
	if req.Audio == nil {
		return nil, fmt.Errorf("audio is required")
	}
	ctx, cancel := c.conn.ContextWithMetadata(ctx)
	defer cancel()

	resp, err := c.stub().Recognize(ctx, &RecognizeRequest{
		Config: req.buildConfig(),
		Audio:  req.Audio.Data(),
	})
	if err != nil {
		return nil, fmt.Errorf("Recognize: %w", err)
	}

	result := &RecognizeResult{}
	for _, r := range resp.GetResults() {
		// The endpoint may return a SpeechRecognitionResult with no alternatives
		// (observed with requests that leave max_alternatives unset); skip it
		// rather than indexing past the end.
		alts := r.GetAlternatives()
		if len(alts) == 0 {
			continue
		}
		result.Results = append(result.Results, Result{
			ChannelTag:     r.GetChannelTag(),
			AudioProcessed: r.GetAudioProcessed(),
			Transcript:     alts[0].GetTranscript(),
			Confidence:     alts[0].GetConfidence(),
			Words:          convertWords(alts[0].GetWords()),
		})
	}
	if len(result.Results) == 0 {
		return result, fmt.Errorf("no recognition results returned (check --max-alternatives)")
	}
	return result, nil
}

// ListModels returns the offline ASR models the endpoint offers, grouped by
// language code, mirroring the Python --list-models output.
func (c *ASRClient) ListModels(ctx context.Context) (map[string][]string, error) {
	ctx, cancel := c.conn.ContextWithMetadata(ctx)
	defer cancel()

	resp, err := c.stub().GetRivaSpeechRecognitionConfig(ctx, &RivaSpeechRecognitionConfigRequest{})
	if err != nil {
		return nil, fmt.Errorf("GetRivaSpeechRecognitionConfig: %w", err)
	}
	models := map[string][]string{}
	for _, mc := range resp.GetModelConfig() {
		if mc.GetParameters()["type"] != "offline" {
			continue
		}
		lang := mc.GetParameters()["language_code"]
		models[lang] = append(models[lang], mc.GetModelName())
	}
	return models, nil
}

// RecognizeResult carries one result per returned channel.
type RecognizeResult struct {
	Results []Result
}

// Result is one channel's transcript and words.
type Result struct {
	ChannelTag     int32
	AudioProcessed float32
	Transcript     string
	Confidence     float32
	Words          []Word
}

// Word is one recognized word with timing and confidence.
type Word struct {
	Word        string
	StartTime   int32
	EndTime     int32
	Confidence  float32
	SpeakerTag  int32
	LanguageTag string
}

func convertWords(in []*WordInfo) []Word {
	out := make([]Word, 0, len(in))
	for _, w := range in {
		out = append(out, Word{
			Word:        w.GetWord(),
			StartTime:   w.GetStartTime(),
			EndTime:     w.GetEndTime(),
			Confidence:  w.GetConfidence(),
			SpeakerTag:  w.GetSpeakerTag(),
			LanguageTag: w.GetLanguageCode(),
		})
	}
	return out
}
