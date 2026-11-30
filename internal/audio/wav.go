// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

// Package audio reads PCM WAV headers and payloads, the encoding Riva ASR
// accepts natively. Non-WAV input is detected and reported as an error by the
// caller, which then treats the file as raw PCM.
package audio

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// ErrNotWAV signals that the file has no RIFF/WAVE header.
var ErrNotWAV = errors.New("not a RIFF/WAVE file")

// WAV describes a parsed WAVE file: its format parameters and the PCM payload
// as raw little-endian bytes, matching what Python's wave module exposes.
type WAV struct {
	encoding      uint16
	channels      uint16
	sampleRate    uint32
	bitsPerSample uint16
	dataBytes     []byte
}

// Channels returns the channel count.
func (w *WAV) Channels() uint16 { return w.channels }

// SampleRate returns the sample rate in Hz.
func (w *WAV) SampleRate() uint32 { return w.sampleRate }

// Duration returns the audio duration in seconds, or 0 when the format is
// unusable.
func (w *WAV) Duration() float64 {
	if w.sampleRate == 0 || w.channels == 0 {
		return 0
	}
	frameSize := int64(w.channels) * int64(w.bitsPerSample) / 8
	if frameSize <= 0 {
		return 0
	}
	return float64(len(w.dataBytes)) / float64(frameSize) / float64(w.sampleRate)
}

// Data returns the raw PCM sample bytes (header stripped).
func (w *WAV) Data() []byte { return w.dataBytes }

// Parse reads and validates a WAV file. Header and data chunks are located by
// walking the chunk list, so files with extra chunks (LIST, fact) and a
// non-zero data-chunk offset are handled.
func Parse(path string) (*WAV, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var riff [12]byte
	if _, err := io.ReadFull(f, riff[:]); err != nil {
		return nil, fmt.Errorf("read header: %w", err)
	}
	if string(riff[0:4]) != "RIFF" || string(riff[8:12]) != "WAVE" {
		return nil, ErrNotWAV
	}

	w := &WAV{}
	for {
		var chunkHeader [8]byte
		if _, err := io.ReadFull(f, chunkHeader[:]); err != nil {
			if err == io.EOF {
				break
			}
			return nil, fmt.Errorf("read chunk header: %w", err)
		}
		id := string(chunkHeader[0:4])
		size := binary.LittleEndian.Uint32(chunkHeader[4:8])

		switch id {
		case "fmt ":
			if size < 16 {
				return nil, fmt.Errorf("fmt chunk too short: %d bytes", size)
			}
			buf := make([]byte, size)
			if _, err := io.ReadFull(f, buf); err != nil {
				return nil, fmt.Errorf("read fmt chunk: %w", err)
			}
			w.encoding = binary.LittleEndian.Uint16(buf[0:2])
			w.channels = binary.LittleEndian.Uint16(buf[2:4])
			w.sampleRate = binary.LittleEndian.Uint32(buf[4:8])
			w.bitsPerSample = binary.LittleEndian.Uint16(buf[14:16])
		case "data":
			w.dataBytes = make([]byte, size)
			if _, err := io.ReadFull(f, w.dataBytes); err != nil {
				if err == io.EOF {
					// Truncated data chunk: keep what is available.
					break
				}
				return nil, fmt.Errorf("read data chunk: %w", err)
			}
		default:
			// Skip unknown chunk, honoring word alignment.
			if _, err := f.Seek(int64(size)+int64(size&1), io.SeekCurrent); err != nil {
				return nil, err
			}
		}
	}

	if w.dataBytes == nil {
		return nil, fmt.Errorf("WAV file has no data chunk")
	}
	if w.channels == 0 || w.sampleRate == 0 || w.bitsPerSample == 0 {
		return nil, fmt.Errorf("WAV file has invalid format parameters (channels=%d, rate=%d, bits=%d)",
			w.channels, w.sampleRate, w.bitsPerSample)
	}
	return w, nil
}

// ValidateForASR reports format parameters Riva cannot transcribe.
func (w *WAV) ValidateForASR() error {
	switch w.encoding {
	case 1, 3: // PCM and IEEE float are accepted.
	default:
		return fmt.Errorf("unsupported WAV encoding %d (only PCM=1 and IEEE float=3 are supported)", w.encoding)
	}
	if w.channels != 1 {
		return fmt.Errorf("expected mono audio, found %d channels", w.channels)
	}
	return nil
}
