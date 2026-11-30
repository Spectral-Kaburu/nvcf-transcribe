// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

// Package config resolves transcription settings from CLI flags, environment
// variables and .env files, mirroring the precedence used by nvcf_transcribe.py.
package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LoadDotEnv parses .env files into the process environment without overriding
// variables that are already set. It loads .env from dir (when dir is non-empty)
// and then from the current working directory, replicating the two-stage
// load_dotenv() calls in nvcf_transcribe.py.
func LoadDotEnv(dir string) {
	for _, d := range candidateDirs(dir) {
		path := filepath.Join(d, ".env")
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		parseDotEnv(f)
		f.Close()
	}
}

func candidateDirs(dir string) []string {
	dirs := make([]string, 0, 3)
	if dir != "" {
		dirs = append(dirs, dir)
	}
	if wd, err := os.Getwd(); err == nil && wd != dir {
		dirs = append(dirs, wd)
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, home)
	}
	return dirs
}

func parseDotEnv(f *os.File) {
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		// Strip surrounding quotes, keeping the inner text verbatim.
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') ||
				(value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		if _, exists := os.LookupEnv(key); !exists {
			os.Setenv(key, value)
		}
	}
}

// LookupChain returns the first non-empty value among the named environment
// variables, or def when none is set. It mirrors os.getenv(...) or <default>.
func LookupChain(def string, keys ...string) string {
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return def
}

// value returns the first non-empty environment variable among keys, or "".
func value(keys ...string) string {
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// Scope identifies which NVCF service a binary targets. ASR and TTS are
// separate deployments with separate function IDs, so scope-specific names
// exist to configure both from a single .env file.
type Scope string

const (
	// ScopeASR targets the Riva ASR (speech-to-text) deployment.
	ScopeASR Scope = "ASR"
	// ScopeTTS targets the Riva TTS (text-to-speech) deployment.
	ScopeTTS Scope = "TTS"
)

// FunctionID resolves the NVCF function ID for a scope.
//
// NVCF_ASR_FUNCTION_ID and NVCF_TTS_FUNCTION_ID are the preferred names. ASR
// alone falls back to the legacy unsuffixed NVCF_FUNCTION_ID, because that
// variable historically held the ASR deployment and existing .env files set it.
//
// TTS deliberately does not inherit it: pointing the TTS client at an ASR
// function would fail later with "no voice available" instead of naming the
// real problem, and both binaries reading one name was the original defect.
func FunctionID(s Scope) string {
	if s == ScopeTTS {
		return value("NVCF_TTS_FUNCTION_ID")
	}
	return value("NVCF_ASR_FUNCTION_ID", "NVCF_FUNCTION_ID")
}

// APIKey resolves the NGC API key, which is shared by both services.
func APIKey() string { return value("NVCF_API_KEY", "NGC_API_KEY") }

// Server resolves the NVCF endpoint, which is shared by both services.
func Server(def string) string {
	if v := value("NVCF_SERVER"); v != "" {
		return v
	}
	return def
}

// Language resolves the default language code for a scope. The legacy shared
// names stay as the lowest-priority fallback so existing .env files keep
// working, but a scope-specific value always wins over them.
func Language(s Scope, def string) string {
	switch s {
	case ScopeTTS:
		if v := value("NVCF_TTS_LANGUAGE"); v != "" {
			return v
		}
	default:
		if v := value("NVCF_ASR_LANGUAGE"); v != "" {
			return v
		}
	}
	if v := value("DEFAULT_LANGUAGE", "NVCF_LANGUAGE_CODE"); v != "" {
		return v
	}
	return def
}

// Voice resolves the default TTS voice name, used when --voice is not given.
func Voice() string { return value("NVCF_TTS_VOICE") }

// MaskKey renders a secret with only its last few characters visible, so help
// output can confirm which credential is in use without leaking the whole key.
func MaskKey(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return "(unset)"
	}
	if len(key) <= 8 {
		return "****"
	}
	return "****" + key[len(key)-4:]
}

// Err wraps a configuration problem with the env var names involved, so the
// caller can print a remediation hint.
func Err(what string, keys ...string) error {
	return fmt.Errorf("%s (set %s or pass the corresponding flag)", what, strings.Join(keys, " / "))
}
