// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package main

import (
	"sort"

	"nvcf-transcribe/internal/boost"
)

// applyPersistentBoost adds stored phrases in stable order. Explicit CLI
// phrases come first, and an explicit CLI score takes precedence over storage.
func (o *Options) applyPersistentBoost(path string) error {
	words, err := boost.Load(path)
	if err != nil {
		return err
	}
	if len(words) == 0 {
		return nil
	}
	phrases := make([]string, 0, len(words))
	maxScore := 0
	for phrase, score := range words {
		phrases = append(phrases, phrase)
		if score > maxScore {
			maxScore = score
		}
	}
	sort.Strings(phrases)
	o.BoostedLMWords = append(o.BoostedLMWords, phrases...)
	if !o.boostScoreSet {
		o.BoostedLMScore = float32(maxScore)
	}
	return nil
}
