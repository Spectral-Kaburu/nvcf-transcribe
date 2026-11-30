// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

// Package riva wraps the generated Riva gRPC stubs with the connection and
// request plumbing needed for NVCF ASR and TTS.
package riva

import (
	"context"
	"crypto/tls"
	"fmt"
	"time"

	grpcc "google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"nvcf-transcribe/internal/audio"
)

// Config holds everything needed to reach a Riva endpoint.
type Config struct {
	Server        string            // host:port
	APIKey        string            // NGC API key sent as Bearer token
	FunctionID    string            // NVCF function id sent as function-id metadata
	UseSSL        bool              // whether to use TLS (default true for NVCF)
	Plaintext     bool              // send over h2c with no TLS at all (local servers)
	MaxMsgBytes   int               // per-message gRPC limit
	ExtraMetadata map[string]string // additional metadata pairs
	Timeout       time.Duration     // per-request timeout; defaults to defaultTimeout
}

// defaultTimeout is applied when the caller leaves Config.Timeout unset.
const defaultTimeout = 10 * time.Minute

// Connection is a gRPC connection to one Riva endpoint with NVCF auth metadata
// prepared. It is the shared base for the ASR and TTS clients.
type Connection struct {
	cfg     Config
	conn    *grpcc.ClientConn
	md      metadata.MD
	timeout time.Duration
}

// Dial establishes the gRPC connection and prepares per-request metadata.
func Dial(cfg Config) (*Connection, error) {
	if cfg.Server == "" {
		return nil, fmt.Errorf("server address is empty")
	}
	opts := []grpcc.DialOption{
		grpcc.WithDefaultCallOptions(grpcc.MaxCallRecvMsgSize(cfg.MaxMsgBytes), grpcc.MaxCallSendMsgSize(cfg.MaxMsgBytes)),
	}

	switch {
	case cfg.Plaintext:
		// No TLS at all, for local Riva servers that do not terminate it.
		opts = append(opts, grpcc.WithTransportCredentials(insecure.NewCredentials()))
	case !cfg.UseSSL:
		// --insecure skips certificate verification; the channel stays TLS so
		// ALPN negotiation still works.
		opts = append(opts, grpcc.WithTransportCredentials(credentials.NewTLS(&tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true, //nolint:gosec // skips verification on purpose
		})))
	default:
		opts = append(opts, grpcc.WithTransportCredentials(credentials.NewTLS(&tls.Config{
			MinVersion: tls.VersionTLS12,
		})))
	}

	// grpc.NewClient is lazy: it fails only for a malformed address, not an
	// unreachable host, which surfaces later per-call. The error is returned
	// unwrapped because callers print the server address themselves.
	conn, err := grpcc.NewClient(cfg.Server, opts...)
	if err != nil {
		return nil, fmt.Errorf("invalid server address: %w", err)
	}

	md := metadata.Pairs("function-id", cfg.FunctionID)
	if cfg.APIKey != "" {
		md.Set("authorization", "Bearer "+cfg.APIKey)
	}
	for k, v := range cfg.ExtraMetadata {
		md.Set(k, v)
	}

	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	return &Connection{cfg: cfg, conn: conn, md: md, timeout: timeout}, nil
}

// Close releases the underlying connection.
func (c *Connection) Close() error { return c.conn.Close() }

// Timeout returns the configured request timeout.
func (c *Connection) Timeout() time.Duration { return c.timeout }

// ContextWithMetadata attaches NVCF auth metadata to a context, bounded by the
// configured request timeout.
func (c *Connection) ContextWithMetadata(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	return metadata.NewOutgoingContext(ctx, c.md), cancel
}

// ASR returns an ASR client bound to this connection.
func (c *Connection) ASR() *ASRClient { return &ASRClient{conn: c} }

// TTS returns a TTS client bound to this connection.
func (c *Connection) TTS() *TTSClient { return &TTSClient{conn: c} }

// AudioFormat describes the output audio geometry shared with the WAV writer.
type AudioFormat struct {
	SampleRate uint32
	Channels   uint16
	BitsDepth  uint16 // 16 or 32
}

// Header converts the format to the WAV writer's header type.
func (f AudioFormat) Header() audio.WAVHeader {
	return audio.WAVHeader{
		SampleRate:    f.SampleRate,
		Channels:      f.Channels,
		BitsPerSample: f.BitsDepth,
	}
}
