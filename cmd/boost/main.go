// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

// boost manages the persistent word list automatically used by transcribe.
package main

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	booststore "nvcf-transcribe/internal/boost"
)

func main() {
	path, err := booststore.DefaultPath()
	if err != nil {
		fmt.Fprintf(os.Stderr, "boost: %v\n", err)
		os.Exit(1)
	}
	os.Exit(run(os.Args[1:], path, os.Stdout, os.Stderr))
}

func run(args []string, path string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr, path)
		return 2
	}

	var err error
	switch args[0] {
	case "add":
		err = add(path, args[1:], stdout)
	case "remove":
		err = remove(path, args[1:], stdout)
	case "list":
		err = list(path, args[1:], stdout)
	case "clear":
		err = clear(path, args[1:], stdout)
	case "help", "--help", "-h":
		printUsage(stdout, path)
		return 0
	default:
		err = add(path, args, stdout)
	}
	if err != nil {
		fmt.Fprintf(stderr, "boost: %v\n", err)
		return 1
	}
	return 0
}

func add(path string, args []string, stdout io.Writer) error {
	word, score, err := parseAdd(args)
	if err != nil {
		return err
	}
	words, err := booststore.Load(path)
	if err != nil {
		return err
	}
	words[word] = score
	if err := booststore.Save(path, words); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Added '%s' with boost score %d\n", word, score)
	return nil
}

func parseAdd(args []string) (string, int, error) {
	word := ""
	score := booststore.DefaultScore
	for i := 0; i < len(args); i++ {
		arg := args[i]
		var value string
		switch {
		case arg == "--score":
			if i+1 >= len(args) {
				return "", 0, fmt.Errorf("--score requires a value")
			}
			i++
			value = args[i]
		case strings.HasPrefix(arg, "--score="):
			value = strings.TrimPrefix(arg, "--score=")
		case strings.HasPrefix(arg, "--"):
			return "", 0, fmt.Errorf("unknown add flag %s", arg)
		default:
			if word != "" {
				return "", 0, fmt.Errorf("add expects one word or quoted phrase")
			}
			word = arg
			continue
		}
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 0 {
			return "", 0, fmt.Errorf("score must be a non-negative integer")
		}
		score = parsed
	}
	word = strings.ToLower(strings.TrimSpace(word))
	if word == "" {
		return "", 0, fmt.Errorf("word cannot be empty")
	}
	return word, score, nil
}

func remove(path string, args []string, stdout io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("remove expects one word or quoted phrase")
	}
	word := strings.ToLower(strings.TrimSpace(args[0]))
	words, err := booststore.Load(path)
	if err != nil {
		return err
	}
	if _, ok := words[word]; !ok {
		return fmt.Errorf("word '%s' not found", word)
	}
	delete(words, word)
	if err := booststore.Save(path, words); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Removed '%s'\n", word)
	return nil
}

func list(path string, args []string, stdout io.Writer) error {
	if len(args) != 0 {
		return fmt.Errorf("list takes no arguments")
	}
	words, err := booststore.Load(path)
	if err != nil {
		return err
	}
	if len(words) == 0 {
		fmt.Fprintln(stdout, "(no boost words configured)")
		return nil
	}
	keys := make([]string, 0, len(words))
	for word := range words {
		keys = append(keys, word)
	}
	sort.Strings(keys)
	for _, word := range keys {
		fmt.Fprintf(stdout, "%s: %d\n", word, words[word])
	}
	return nil
}

func clear(path string, args []string, stdout io.Writer) error {
	if len(args) != 0 {
		return fmt.Errorf("clear takes no arguments")
	}
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			fmt.Fprintln(stdout, "(already empty)")
			return nil
		}
		return fmt.Errorf("clear boost words: %w", err)
	}
	fmt.Fprintln(stdout, "Cleared all boost words")
	return nil
}

func printUsage(w io.Writer, path string) {
	fmt.Fprintf(w, `Manage persistent words automatically used by transcribe.

Usage:
  boost <word or phrase> [--score N]
  boost add <word or phrase> [--score N]
  boost remove <word or phrase>
  boost list
  boost clear

The default score is %d. Scores must be non-negative integers.
Storage: %s
`, booststore.DefaultScore, path)
}
