// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package audio

import (
	"encoding/binary"
	"fmt"
	"os"
)

// WAVHeader describes the PCM geometry of a WAV file to be written.
type WAVHeader struct {
	SampleRate    uint32
	Channels      uint16
	BitsPerSample uint16
}

// WriteWAV writes pcm as a 16-bit or 32-bit mono/stereo RIFF/WAVE file. The
// payload is written verbatim, so the caller must supply samples already in
// little-endian signed format of the declared bit depth.
func WriteWAV(path string, h WAVHeader, pcm []byte) error {
	switch h.BitsPerSample {
	case 16, 32:
	default:
		return fmt.Errorf("unsupported bit depth %d (want 16 or 32)", h.BitsPerSample)
	}
	if h.Channels == 0 {
		return fmt.Errorf("channel count must be non-zero")
	}
	if h.SampleRate == 0 {
		return fmt.Errorf("sample rate must be non-zero")
	}

	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	const (
		fmtsize = 16
		hdrsize = 4 + 8 + 16 + 8 // "WAVE" + fmt hdr + fmt body + data hdr
	)
	riffSize := uint32(hdrsize + len(pcm))
	byteRate := h.SampleRate * uint32(h.Channels) * uint32(h.BitsPerSample) / 8

	header := make([]byte, 0, 44)
	header = append(header, "RIFF"...)
	header = binary.LittleEndian.AppendUint32(header, riffSize)
	header = append(header, "WAVE"...)

	header = append(header, "fmt "...)
	header = binary.LittleEndian.AppendUint32(header, fmtsize)
	// Audio format tag: 1 = PCM, 3 = IEEE float. Riva LINEAR_PCM output is
	// tagged 1; 32-bit output is float only when the endpoint says so, so PCM
	// is used here and callers pass LINEAR_PCM data.
	header = binary.LittleEndian.AppendUint16(header, 1)
	header = binary.LittleEndian.AppendUint16(header, h.Channels)
	header = binary.LittleEndian.AppendUint32(header, h.SampleRate)
	header = binary.LittleEndian.AppendUint32(header, byteRate)
	header = binary.LittleEndian.AppendUint16(header, h.Channels*uint16(h.BitsPerSample)/8) // block align
	header = binary.LittleEndian.AppendUint16(header, h.BitsPerSample)

	header = append(header, "data"...)
	header = binary.LittleEndian.AppendUint32(header, uint32(len(pcm)))

	if _, err := f.Write(header); err != nil {
		return err
	}
	if _, err := f.Write(pcm); err != nil {
		return err
	}
	return f.Sync()
}
