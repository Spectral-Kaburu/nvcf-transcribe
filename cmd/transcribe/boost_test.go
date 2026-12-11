// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package main

import (
	"path/filepath"
	"reflect"
	"testing"

	"nvcf-transcribe/internal/boost"
)

func TestApplyPersistentBoostMergesWordsAndUsesHighestScore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "boost_words.json")
	if err := boost.Save(path, map[string]int{"nvidia riva": 30, "kubernetes": 20}); err != nil {
		t.Fatal(err)
	}
	o, err := parseArgs([]string{"--boosted-lm-words", "Custom Phrase", "input.wav"})
	if err != nil {
		t.Fatal(err)
	}
	if err := o.applyPersistentBoost(path); err != nil {
		t.Fatalf("applyPersistentBoost: %v", err)
	}
	want := []string{"Custom Phrase", "kubernetes", "nvidia riva"}
	if !reflect.DeepEqual(o.BoostedLMWords, want) {
		t.Errorf("boost words = %#v, want %#v", o.BoostedLMWords, want)
	}
	if o.BoostedLMScore != 30 {
		t.Errorf("boost score = %v, want 30", o.BoostedLMScore)
	}
}

func TestApplyPersistentBoostKeepsExplicitScore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "boost_words.json")
	if err := boost.Save(path, map[string]int{"kubernetes": 30}); err != nil {
		t.Fatal(err)
	}
	o, err := parseArgs([]string{"--boosted-lm-score", "6.5", "input.wav"})
	if err != nil {
		t.Fatal(err)
	}
	if err := o.applyPersistentBoost(path); err != nil {
		t.Fatalf("applyPersistentBoost: %v", err)
	}
	if o.BoostedLMScore != 6.5 {
		t.Errorf("boost score = %v, want 6.5", o.BoostedLMScore)
	}
}

func TestApplyPersistentBoostMissingFileLeavesDefaults(t *testing.T) {
	o, err := parseArgs([]string{"input.wav"})
	if err != nil {
		t.Fatal(err)
	}
	if err := o.applyPersistentBoost(filepath.Join(t.TempDir(), "missing.json")); err != nil {
		t.Fatalf("applyPersistentBoost: %v", err)
	}
	if len(o.BoostedLMWords) != 0 || o.BoostedLMScore != defBoostScore {
		t.Errorf("defaults changed: words=%#v score=%v", o.BoostedLMWords, o.BoostedLMScore)
	}
}
