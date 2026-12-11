// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const defaultSentence = "The quick brown fox jumps over the lazy dog, and every voice has its own character, rhythm, and charm."

type reviewData struct {
	SchemaVersion   int                `json:"schema_version"`
	DefaultSentence string             `json:"default_sentence"`
	UpdatedAt       string             `json:"updated_at"`
	Reviews         map[string]*review `json:"reviews"`
}

type review struct {
	FunctionID string   `json:"function_id"`
	Sentence   string   `json:"sentence"`
	Categories []string `json:"categories"`
	Thoughts   string   `json:"thoughts"`
	Plays      int      `json:"plays"`
	UpdatedAt  string   `json:"updated_at"`
}

func newReviewData() *reviewData {
	return &reviewData{
		SchemaVersion:   1,
		DefaultSentence: defaultSentence,
		UpdatedAt:       timestamp(),
		Reviews:         map[string]*review{},
	}
}

func timestamp() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func loadReviews(path string) (*reviewData, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return newReviewData(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("read review data: %w", err)
	}
	var reviews reviewData
	if err := json.Unmarshal(data, &reviews); err != nil {
		return nil, fmt.Errorf("parse review data: %w", err)
	}
	if reviews.SchemaVersion != 1 || reviews.Reviews == nil {
		return nil, fmt.Errorf("unsupported review data; expected schema_version 1")
	}
	if strings.TrimSpace(reviews.DefaultSentence) == "" {
		return nil, fmt.Errorf("invalid empty default_sentence")
	}
	return &reviews, nil
}

func (d *reviewData) save(path string) error {
	d.UpdatedAt = timestamp()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create review directory: %w", err)
	}
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return fmt.Errorf("encode review data: %w", err)
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("write review data: %w", err)
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return fmt.Errorf("replace review data: %w", err)
	}
	return nil
}

func (d *reviewData) forVoice(v voice) *review {
	r, ok := d.Reviews[v.Name]
	if !ok {
		r = &review{
			FunctionID: v.FunctionID,
			Sentence:   d.DefaultSentence,
			Categories: []string{},
			UpdatedAt:  timestamp(),
		}
		d.Reviews[v.Name] = r
	}
	return r
}
