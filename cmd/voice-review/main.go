// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

// voice-review is an interactive, autosaving terminal reviewer for EN-US TTS voices.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"nvcf-transcribe/internal/ui"
)

const categoryHint = "normal, help, urgent, failure, bedtime, success, apology, storytelling, character, avoid"

var deployments = []struct {
	functionID string
	prefix     string
}{
	{"877104f7-e885-42b9-8de8-f6e4c6303969", "Magpie-Multilingual.EN-US."},
	{"ddacc747-1269-4fab-bfd9-8f593dead106", "Chatterbox-Multilingual.en-US."},
}

type voice struct {
	Name       string
	FunctionID string
}

func (v voice) shortName() string {
	_, short, ok := strings.Cut(v.Name, ".")
	if !ok {
		return v.Name
	}
	return short
}

type app struct {
	speak    string
	dataPath string
	data     *reviewData
	voices   []voice
	theme    *ui.Theme
	reader   *bufio.Reader
}

func main() {
	dataPath := flag.String("data", filepath.Join("scripts", "tts", "en_us_voice_reviews.json"), "review JSON path")
	speak := flag.String("speak", "speak", "speak executable")
	listOnly := flag.Bool("list", false, "list voices and review status without playing")
	flag.Parse()

	theme := ui.NewTheme(ui.DefaultPalette())
	data, err := loadReviews(*dataPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "voice-review: %v\n", err)
		os.Exit(1)
	}
	voices, err := fetchCatalog(*speak)
	if err != nil {
		fmt.Fprintf(os.Stderr, "voice-review: %v\n", err)
		os.Exit(1)
	}
	a := &app{
		speak:    *speak,
		dataPath: *dataPath,
		data:     data,
		voices:   voices,
		theme:    theme,
		reader:   bufio.NewReader(os.Stdin),
	}
	if *listOnly {
		a.listVoices()
		return
	}
	if err := a.review(); err != nil {
		fmt.Fprintf(os.Stderr, "voice-review: %v\n", err)
		os.Exit(1)
	}
}

func fetchCatalog(speak string) ([]voice, error) {
	var voices []voice
	seen := map[string]bool{}
	for _, deployment := range deployments {
		cmd := exec.Command(speak, "--function-id", deployment.functionID, "--list-voices")
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			detail := strings.TrimSpace(stderr.String())
			if detail == "" {
				detail = err.Error()
			}
			return nil, fmt.Errorf("discover %s: %s", deployment.functionID, detail)
		}
		var payload map[string]struct {
			Voices []string `json:"voices"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
			return nil, fmt.Errorf("parse catalog for %s: %w", deployment.functionID, err)
		}
		for _, group := range payload {
			for _, name := range group.Voices {
				if strings.HasPrefix(name, deployment.prefix) && !seen[name] {
					voices = append(voices, voice{Name: name, FunctionID: deployment.functionID})
					seen[name] = true
				}
			}
		}
	}
	if len(voices) == 0 {
		return nil, fmt.Errorf("configured deployments returned no EN-US voices")
	}
	return voices, nil
}

func (a *app) review() error {
	fmt.Println(a.theme.Title.Render("  EN-US Voice Review"))
	fmt.Println(a.theme.Muted.Render(fmt.Sprintf("  %d voices  |  autosave: %s", len(a.voices), a.dataPath)))
	a.printControls()

	index := a.firstUnfinished()
	autoplay := true
	for index < len(a.voices) {
		v := a.voices[index]
		r := a.data.forVoice(v)
		a.printVoice(index, v, r)
		if autoplay {
			a.play(v)
		}
		autoplay = false

		command, err := a.readLine(a.theme.Flag.Render("voice-review") + " > ")
		if err == io.EOF {
			fmt.Println()
			break
		}
		if err != nil {
			return err
		}
		command = strings.ToLower(strings.TrimSpace(command))
		switch {
		case command == "", command == "n":
			index++
			autoplay = true
		case command == "r":
			a.play(v)
		case command == "s":
			if err := a.changeSentence(v, r); err != nil {
				return err
			}
		case command == "c":
			if err := a.changeCategories(r); err != nil {
				return err
			}
		case command == "t":
			if err := a.changeThoughts(r); err != nil {
				return err
			}
		case command == "p":
			if index > 0 {
				index--
				autoplay = true
			}
		case command == "l":
			a.listVoices()
		case command == "q":
			index = len(a.voices)
		case command == "h" || command == "?":
			a.printControls()
		default:
			jump, err := strconv.Atoi(command)
			if err != nil || jump < 1 || jump > len(a.voices) {
				fmt.Println(a.theme.Warn.Render("Unknown command. Press H for help."))
				continue
			}
			index = jump - 1
			autoplay = true
		}
	}
	if err := a.data.save(a.dataPath); err != nil {
		return err
	}
	fmt.Println(a.theme.OK.Render("Saved") + " " + a.theme.Muted.Render(a.dataPath))
	return nil
}

func (a *app) printControls() {
	keys := [][]string{
		{"R", "replay"}, {"S", "sentence"}, {"C", "categories"}, {"T", "thoughts"},
		{"N / Enter", "next"}, {"P", "previous"}, {"L", "list"}, {"1-N", "jump"}, {"Q", "quit"}, {"H", "help"},
	}
	var lines []string
	for _, key := range keys {
		lines = append(lines, a.theme.Flag.Render(key[0])+" "+a.theme.Muted.Render(key[1]))
	}
	fmt.Println(a.theme.Muted.Render("  Controls"))
	fmt.Println("  " + strings.Join(lines[:4], "  "))
	fmt.Println("  " + strings.Join(lines[4:], "  "))
}

func (a *app) printVoice(index int, v voice, r *review) {
	categories := strings.Join(r.Categories, ", ")
	if categories == "" {
		categories = "not classified"
	}
	thoughts := r.Thoughts
	if thoughts == "" {
		thoughts = "no thoughts yet"
	}
	content := fmt.Sprintf("%s\n%s\n\n%s  %s\n%s  %s\n%s  %s\n%s  %d",
		a.theme.Muted.Render(fmt.Sprintf("VOICE %d OF %d", index+1, len(a.voices))),
		a.theme.Label.Render(v.shortName()),
		a.theme.Flag.Render("Sentence "), ui.Wrap(r.Sentence, 60),
		a.theme.Flag.Render("Categories"), categories,
		a.theme.Flag.Render("Thoughts  "), thoughts,
		a.theme.Flag.Render("Plays     "), r.Plays,
	)
	fmt.Println(a.theme.Panel.Width(78).Render(content))
}

func (a *app) play(v voice) {
	r := a.data.forVoice(v)
	cmd := exec.Command(a.speak, "--function-id", v.FunctionID, "--voice", v.Name, "--text", r.Sentence)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Println(a.theme.Err.Render("Playback failed; press R to retry."))
		return
	}
	r.Plays++
	r.UpdatedAt = timestamp()
	if err := a.data.save(a.dataPath); err != nil {
		fmt.Println(a.theme.Err.Render("Autosave failed: " + err.Error()))
	}
}

func (a *app) changeSentence(v voice, r *review) error {
	value, err := a.readLine("New sentence (empty keeps current):\n> ")
	if err != nil {
		return err
	}
	if value = strings.TrimSpace(value); value != "" {
		r.Sentence = value
		r.UpdatedAt = timestamp()
		if err := a.data.save(a.dataPath); err != nil {
			return err
		}
		a.play(v)
	}
	return nil
}

func (a *app) changeCategories(r *review) error {
	prompt := fmt.Sprintf("Categories [%s]\n(empty keeps current; '-' clears)\n> ", categoryHint)
	value, err := a.readLine(prompt)
	if err != nil {
		return err
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	if value == "-" {
		r.Categories = []string{}
	} else {
		seen := map[string]bool{}
		r.Categories = nil
		for _, category := range strings.Split(value, ",") {
			category = strings.TrimSpace(category)
			if category != "" && !seen[category] {
				r.Categories = append(r.Categories, category)
				seen[category] = true
			}
		}
	}
	r.UpdatedAt = timestamp()
	return a.data.save(a.dataPath)
}

func (a *app) changeThoughts(r *review) error {
	value, err := a.readLine("Your thoughts (empty keeps current; '-' clears):\n> ")
	if err != nil {
		return err
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	if value == "-" {
		value = ""
	}
	r.Thoughts = value
	r.UpdatedAt = timestamp()
	return a.data.save(a.dataPath)
}

func (a *app) readLine(prompt string) (string, error) {
	fmt.Print(prompt)
	line, err := a.reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func (a *app) firstUnfinished() int {
	for i, v := range a.voices {
		r, ok := a.data.Reviews[v.Name]
		if !ok || (len(r.Categories) == 0 && r.Thoughts == "") {
			return i
		}
	}
	return 0
}

func (a *app) listVoices() {
	fmt.Println(a.theme.SectionH.Render("  EN-US voices"))
	for i, v := range a.voices {
		r, ok := a.data.Reviews[v.Name]
		status := a.theme.Muted.Render("not played")
		if ok && (len(r.Categories) > 0 || r.Thoughts != "") {
			status = a.theme.OK.Render("reviewed")
		} else if ok {
			status = a.theme.Warn.Render(fmt.Sprintf("played %dx; needs classification", r.Plays))
		}
		name := a.theme.Label.Render(fmt.Sprintf("%-38s", v.shortName()))
		fmt.Printf("%2d. %s %s\n", i+1, name, status)
	}
}
