// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// stderrReporter is the single boundary for command diagnostics. Multi-line
// errors (notably external player output) keep every line and every line is
// attributed to speak, including when stdout is redirected or used for JSON.
type stderrReporter struct {
	out io.Writer
}

func (r stderrReporter) Error(err error) {
	r.print("error", err)
}

func (r stderrReporter) Warning(err error) {
	r.print("warning", err)
}

func (r stderrReporter) print(kind string, err error) {
	if err == nil {
		return
	}
	prefix := "speak: "
	if kind == "warning" {
		prefix += "warning: "
	}
	for _, line := range strings.Split(strings.TrimRight(err.Error(), "\r\n"), "\n") {
		fmt.Fprintf(r.out, "%s%s\n", prefix, strings.TrimSuffix(line, "\r"))
	}
}

var stderr = stderrReporter{out: os.Stderr}
