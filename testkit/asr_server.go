// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package testkit

import (
	"context"
	"net"

	"google.golang.org/grpc"

	"nvcf-transcribe/internal/riva"
)

// ASRServer implements enough of RivaSpeechRecognitionServer to exercise the
// transcribe binary, and records the requests it received for assertions.
type ASRServer struct {
	riva.UnimplementedRivaSpeechRecognitionServer

	Requests []*riva.RecognizeRequest
	Results  []*riva.SpeechRecognitionResult
}

// StartASRServer listens on 127.0.0.1:0 and serves in a background goroutine.
// Returned addr is "host:port".
func StartASRServer(srv *ASRServer) (string, func(), error) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	gs := grpc.NewServer()
	riva.RegisterRivaSpeechRecognitionServer(gs, srv)
	go func() { _ = gs.Serve(lis) }()
	return lis.Addr().String(), gs.Stop, nil
}

// Recognize records the request and returns the configured recognition results.
func (s *ASRServer) Recognize(ctx context.Context, req *riva.RecognizeRequest) (*riva.RecognizeResponse, error) {
	s.Requests = append(s.Requests, req)
	return &riva.RecognizeResponse{Results: s.Results}, nil
}
