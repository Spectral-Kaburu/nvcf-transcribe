// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

// Package boost stores the persistent phrases shared by boost and transcribe.
package boost

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const DefaultScore = 5

// DefaultPath returns the per-user boost word list location.
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config directory: %w", err)
	}
	return filepath.Join(dir, "spectrestt", "boost_words.json"), nil
}

// Load reads a word list. A missing file is an empty configuration.
func Load(path string) (map[string]int, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return map[string]int{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read boost words %s: %w", path, err)
	}
	var words map[string]int
	if err := json.Unmarshal(data, &words); err != nil {
		return nil, fmt.Errorf("parse boost words %s: %w", path, err)
	}
	if words == nil {
		words = map[string]int{}
	}
	for word, score := range words {
		if strings.TrimSpace(word) == "" {
			return nil, fmt.Errorf("parse boost words %s: word cannot be empty", path)
		}
		if score < 0 {
			return nil, fmt.Errorf("parse boost words %s: score for %q must be non-negative", path, word)
		}
	}
	return words, nil
}

// Save atomically replaces a word list with an owner-only JSON file.
func Save(path string, words map[string]int) error {
	if words == nil {
		words = map[string]int{}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create boost config directory: %w", err)
	}
	data, err := json.MarshalIndent(words, "", "  ")
	if err != nil {
		return fmt.Errorf("encode boost words: %w", err)
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write boost words: %w", err)
	}
	if err := os.Chmod(temporary, 0o600); err != nil {
		_ = os.Remove(temporary)
		return fmt.Errorf("restrict boost words permissions: %w", err)
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return fmt.Errorf("replace boost words: %w", err)
	}
	return nil
}
