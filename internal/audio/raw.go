// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package audio

// Raw describes bytes to send verbatim, with format hints supplied by flags
// instead of a WAV header. It exists so --raw needs no second code path in the
// Riva client: the same RecognitionConfig builder accepts it.
type Raw struct {
	Data     []byte
	Rate     uint32
	Channels uint16
}

// AsWAV adapts raw bytes to the WAV type the request builder consumes. Duration
// is approximated as zero because no sample width is known without a header.
func (r Raw) AsWAV() WAV {
	return WAV{
		encoding:      1,
		channels:      r.Channels,
		sampleRate:    r.Rate,
		bitsPerSample: 16,
		dataBytes:     r.Data,
	}
}
