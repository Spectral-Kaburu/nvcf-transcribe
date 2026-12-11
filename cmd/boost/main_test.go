// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	booststore "nvcf-transcribe/internal/boost"
)

func runBoost(path string, args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	code := run(args, path, &stdout, &stderr)
	return stdout.String(), stderr.String(), code
}

func TestAddNormalizesWordsAndListsThemInOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "boost_words.json")
	if _, stderr, code := runBoost(path, "add", " NVIDIA Riva ", "--score", "30"); code != 0 {
		t.Fatalf("add phrase exited %d: %s", code, stderr)
	}
	if _, stderr, code := runBoost(path, "add", "Kubernetes"); code != 0 {
		t.Fatalf("add word exited %d: %s", code, stderr)
	}
	words, err := booststore.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]int{"nvidia riva": 30, "kubernetes": 5}; !reflect.DeepEqual(words, want) {
		t.Errorf("stored words = %#v, want %#v", words, want)
	}
	stdout, stderr, code := runBoost(path, "list")
	if code != 0 {
		t.Fatalf("list exited %d: %s", code, stderr)
	}
	if want := "kubernetes: 5\nnvidia riva: 30\n"; stdout != want {
		t.Errorf("list output = %q, want %q", stdout, want)
	}
}

func TestShorthandAddUsesDefaultScore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "boost_words.json")
	stdout, stderr, code := runBoost(path, "WakeWord")
	if code != 0 {
		t.Fatalf("shorthand add exited %d: %s", code, stderr)
	}
	if want := "Added 'wakeword' with boost score 5\n"; stdout != want {
		t.Errorf("output = %q, want %q", stdout, want)
	}
	words, err := booststore.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]int{"wakeword": 5}; !reflect.DeepEqual(words, want) {
		t.Errorf("stored words = %#v, want %#v", words, want)
	}
}

func TestRemoveDeletesWord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "boost_words.json")
	if _, stderr, code := runBoost(path, "add", "kubernetes"); code != 0 {
		t.Fatalf("add exited %d: %s", code, stderr)
	}
	if _, stderr, code := runBoost(path, "remove", "Kubernetes"); code != 0 {
		t.Fatalf("remove exited %d: %s", code, stderr)
	}
	stdout, _, _ := runBoost(path, "list")
	if stdout != "(no boost words configured)\n" {
		t.Errorf("list after remove = %q", stdout)
	}
}

func TestClearRemovesConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "boost_words.json")
	if _, stderr, code := runBoost(path, "add", "kubernetes"); code != 0 {
		t.Fatalf("add exited %d: %s", code, stderr)
	}
	if _, stderr, code := runBoost(path, "clear"); code != 0 {
		t.Fatalf("clear exited %d: %s", code, stderr)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("config still exists after clear: %v", err)
	}
}

func TestAddRejectsNegativeScore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "boost_words.json")
	_, stderr, code := runBoost(path, "add", "kubernetes", "--score", "-1")
	if code == 0 {
		t.Fatal("add accepted a negative score")
	}
	if stderr == "" {
		t.Error("negative score produced no error")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("invalid add created config: %v", err)
	}
}
