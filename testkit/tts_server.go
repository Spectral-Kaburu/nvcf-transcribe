// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

// Package testkit provides a local Riva TTS/ASR gRPC server so the speak and
// transcribe binaries can be verified end to end over a real gRPC connection
// without access to an NVCF deployment. It implements the generated server
// interface, so requests exercise exactly the wire path production uses.
package testkit

import (
	"context"
	"fmt"
	"math"
	"net"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"nvcf-transcribe/internal/riva"
)

// TTSServer implements enough of RivaSpeechSynthesisServer to exercise the
// speak binary, and records the requests it received for assertions.
type TTSServer struct {
	riva.UnimplementedRivaSpeechSynthesisServer

	// Requests lists the SynthesizeSpeechRequests received, in order.
	Requests []*riva.SynthesizeSpeechRequest

	// StreamRequests lists requests received via SynthesizeOnline.
	StreamRequests []*riva.SynthesizeSpeechRequest

	// ConfigRequests and RequestFunctionIDs record incoming function-id metadata.
	ConfigRequests     []string
	RequestFunctionIDs []string

	// Catalogs and CatalogErrors customize GetRivaSynthesisConfig by function ID.
	Catalogs      map[string][]*riva.RivaSynthesisConfigResponse_Config
	CatalogErrors map[string]error

	// SynthWords, when set, is the word-timing metadata returned with audio.
	SynthWords []*riva.WordTiming

	// EmptyAudio makes Synthesize and SynthesizeOnline return a zero-length
	// audio payload with no error, reproducing the silent-failure case that
	// talk.py once wrote as a header-only WAV.
	EmptyAudio bool

	// MetaOnlyChunk makes SynthesizeOnline send real audio and then a trailing
	// chunk with metadata but no audio, as word-timing models do. A client that
	// treats "no audio in a chunk" as fatal would wrongly fail here.
	MetaOnlyChunk bool

	listener net.Listener
}

// StartTTSServer listens on 127.0.0.1:0 and serves in a background goroutine.
// Returned addr is "host:port".
func StartTTSServer(srv *TTSServer) (string, func(), error) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	gs := grpc.NewServer()
	riva.RegisterRivaSpeechSynthesisServer(gs, srv)
	go func() { _ = gs.Serve(lis) }()
	addr := lis.Addr().String()
	return addr, gs.Stop, nil
}

// Synthesize returns a fixed-length 16-bit PCM payload so the caller can assert
// on the resulting WAV, plus metadata when word timings were requested.
// notAvailable mirrors the NVCF error for a voice the deployment lacks, as a
// real gRPC status so the client's exit-code mapping is exercised.
func notAvailable(voice, language string) error {
	return status.Error(codes.InvalidArgument,
		fmt.Sprintf("Model is not available on server: Voice %s for language %s not found. Please specify the voice name in your SynthesizeSpeechRequest.", voice, language))
}

func incomingFunctionID(ctx context.Context) string {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return ""
	}
	values := md.Get("function-id")
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func (s *TTSServer) Synthesize(ctx context.Context, req *riva.SynthesizeSpeechRequest) (*riva.SynthesizeSpeechResponse, error) {
	s.Requests = append(s.Requests, req)
	s.RequestFunctionIDs = append(s.RequestFunctionIDs, incomingFunctionID(ctx))
	if req.GetVoiceName() == "" && s.Catalogs == nil {
		return nil, notAvailable("", req.GetLanguageCode())
	}
	if req.GetVoiceName() != "" && !strings.HasPrefix(req.GetVoiceName(), "Chatterbox") {
		return nil, notAvailable(req.GetVoiceName(), req.GetLanguageCode())
	}

	resp := &riva.SynthesizeSpeechResponse{}
	if !s.EmptyAudio {
		resp.Audio = tone(req.GetSampleRateHz(), 0.25)
	}
	if req.GetEnableWordTimeOffsets() {
		resp.Meta = &riva.SynthesizeSpeechResponseMetadata{
			Text:          req.GetText(),
			ProcessedText: req.GetText(),
			Words:         s.SynthWords,
		}
	}
	return resp, nil
}

// SynthesizeOnline splits the response into three chunks, mirroring how a
// real service yields audio incrementally, with timings on a final
// metadata-only message.
func (s *TTSServer) SynthesizeOnline(stream grpc.BidiStreamingServer[riva.SynthesizeSpeechRequest, riva.SynthesizeSpeechResponse]) error {
	for {
		req, err := stream.Recv()
		if err != nil {
			// io.EOF is how the client signals "no more requests"; returning
			// nil here ends the RPC cleanly, which closes the response stream.
			return nil
		}
		s.StreamRequests = append(s.StreamRequests, req)
		if req.GetVoiceName() == "" {
			return notAvailable("", req.GetLanguageCode())
		}
		pcm := tone(req.GetSampleRateHz(), 0.75)
		if s.EmptyAudio {
			// A metadata-only stream, as a model that produces no audio.
			if err := stream.Send(&riva.SynthesizeSpeechResponse{}); err != nil {
				return err
			}
			return nil
		}
		// Three chunks, split at ceil boundaries so every byte is sent exactly
		// once and in order — a remainder would go missing and truncate audio.
		third := (len(pcm) + 2) / 3
		for i := range 3 {
			start := i * third
			end := min(start+third, len(pcm))
			if start >= end {
				break
			}
			if err := stream.Send(&riva.SynthesizeSpeechResponse{Audio: pcm[start:end]}); err != nil {
				return err
			}
		}
		if req.GetEnableWordTimeOffsets() {
			// Trailing metadata-only chunk, exactly as a word-timing model
			// emits after its audio chunks.
			if err := stream.Send(&riva.SynthesizeSpeechResponse{
				Meta: &riva.SynthesizeSpeechResponseMetadata{Words: s.SynthWords},
			}); err != nil {
				return err
			}
		} else if s.MetaOnlyChunk {
			if err := stream.Send(&riva.SynthesizeSpeechResponse{
				Meta: &riva.SynthesizeSpeechResponseMetadata{Text: req.GetText()},
			}); err != nil {
				return err
			}
		}
	}
}

// GetRivaSynthesisConfig reports one multilingual model with two subvoices, in
// the parameter shape talk.py's --list-voices parses.
func (s *TTSServer) GetRivaSynthesisConfig(ctx context.Context, req *riva.RivaSynthesisConfigRequest) (*riva.RivaSynthesisConfigResponse, error) {
	functionID := incomingFunctionID(ctx)
	s.ConfigRequests = append(s.ConfigRequests, functionID)
	if err := s.CatalogErrors[functionID]; err != nil {
		return nil, err
	}
	if s.Catalogs != nil {
		return &riva.RivaSynthesisConfigResponse{ModelConfig: s.Catalogs[functionID]}, nil
	}
	return &riva.RivaSynthesisConfigResponse{
		ModelConfig: []*riva.RivaSynthesisConfigResponse_Config{
			{
				ModelName: "chatterbox-multilingual",
				Parameters: map[string]string{
					"language_code": "en-US",
					"voice_name":    "Chatterbox-Multilingual",
					"subvoices":     "en-US.Male:1,en-US.Female:2",
				},
			},
		},
	}, nil
}

// tone generates a mono 16-bit 440 Hz sine of dur seconds at rate Hz.
func tone(rate int32, dur float64) []byte {
	n := int(float64(rate) * dur)
	out := make([]byte, n*2)
	for i := range n {
		v := int16(8000 * math.Sin(2*math.Pi*440*float64(i)/float64(rate)))
		out[2*i], out[2*i+1] = byte(v), byte(uint16(v)>>8)
	}
	return out
}
