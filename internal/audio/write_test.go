// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package audio

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteWAVRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.wav")

	// 100 Hz sine, 8 kHz, 16-bit mono, 0.25 s.
	const (
		rate = 8000
		n    = rate / 4
	)
	pcm := make([]byte, n*2)
	for i := range n {
		v := int16(12000 * math.Sin(2*math.Pi*100*float64(i)/rate))
		pcm[2*i] = byte(v)
		pcm[2*i+1] = byte(uint16(v) >> 8)
	}

	if err := WriteWAV(path, WAVHeader{SampleRate: rate, Channels: 1, BitsPerSample: 16}, pcm); err != nil {
		t.Fatalf("WriteWAV: %v", err)
	}

	got, err := Parse(path)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.SampleRate() != rate {
		t.Errorf("sample rate = %d, want %d", got.SampleRate(), rate)
	}
	if got.Channels() != 1 {
		t.Errorf("channels = %d, want 1", got.Channels())
	}
	if !bytes.Equal(got.Data(), pcm) {
		t.Errorf("payload mismatch: got %d bytes, want %d", len(got.Data()), len(pcm))
	}
	// 0.25 s of audio, so duration must round to a quarter second.
	if d := got.Duration(); math.Abs(d-0.25) > 0.001 {
		t.Errorf("duration = %v, want 0.25", d)
	}

	// The header must declare exactly the payload length, or players truncate.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(44 + len(pcm)); info.Size() != want {
		t.Errorf("file size = %d, want %d (44-byte header + payload)", info.Size(), want)
	}
}

// TestParseHandlesExtraChunks covers files with a LIST chunk before "data",
// which WAV writers commonly emit and which naive parsers mis-read.
func TestParseHandlesExtraChunks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "extra.wav")

	// Hand-build: RIFF/WAVE + fmt(16) + LIST + data, byte by byte, so the test
	// does not depend on the writer it is checking.
	fmtBody := make([]byte, 16)
	// encoding=1 (PCM), channels=1
	fmtBody[0], fmtBody[1] = 1, 0
	fmtBody[2], fmtBody[3] = 1, 0
	// sample rate = 16000
	fmtBody[4], fmtBody[5] = 0x80, 0x3e
	// bits = 16
	fmtBody[14], fmtBody[15] = 16, 0

	data := []byte{0x01, 0x02, 0x03, 0x04}

	body := bytes.Buffer{}
	body.WriteString("WAVE")
	wf := &body
	wf.WriteString("fmt ")
	n16 := uint32(16)
	wf.Write([]byte{byte(n16), byte(n16 >> 8), byte(n16 >> 16), byte(n16 >> 24)})
	wf.Write(fmtBody)
	wf.WriteString("LIST")
	n4 := uint32(4)
	wf.Write([]byte{byte(n4), byte(n4 >> 8), byte(n4 >> 16), byte(n4 >> 24)})
	wf.WriteString("INFO")
	wf.WriteString("data")
	nd := uint32(len(data))
	wf.Write([]byte{byte(nd), byte(nd >> 8), byte(nd >> 16), byte(nd >> 24)})
	wf.Write(data)

	var riff bytes.Buffer
	riff.WriteString("RIFF")
	total := uint32(body.Len())
	riff.Write([]byte{byte(total), byte(total >> 8), byte(total >> 16), byte(total >> 24)})
	riff.Write(body.Bytes())

	if err := os.WriteFile(path, riff.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	w, err := Parse(path)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if w.SampleRate() != 16000 {
		t.Errorf("sample rate = %d, want 16000", w.SampleRate())
	}
	if !bytes.Equal(w.Data(), data) {
		t.Errorf("payload = %v, want %v (LIST chunk must be skipped)", w.Data(), data)
	}
}

func TestParseRejectsNonWAV(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notwav.bin")
	if err := os.WriteFile(path, []byte("just some text, definitely not a riff"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(path); err != ErrNotWAV {
		t.Errorf("err = %v, want ErrNotWAV", err)
	}
}
