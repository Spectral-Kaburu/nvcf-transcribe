// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

// Package audio performs the CLI's side of audio handling. This file lowers
// other applications' audio while our own synthesis plays, so a spoken message
// stays audible next to music or a browser video, then puts it back.
//
// Unducking is best-effort by design: the user's mixer must not be left dirty,
// but nothing here can stop playback. Every call site therefore wraps Duck in
// `defer d.Restore()` and treats a Duck error as advisory (warn and keep
// playing).
package audio

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// DefDuckPercent is the default amount other streams are lowered: to 40% of
// their own level. Never 0 (a no-op that hides a broken backend) and never 100
// (indistinguishable from a mute bug).
const DefDuckPercent = 40

// minRestoredPercent guards the restore path against saturating a stream at 0%
// (muted): restoring it literally would silence an application that was muted
// anyway. Streams already at the target need no write at all, which the diff
// loop in Duck handles first.
const minRestoredPercent = 1

// Backend names the audio server interface used to move other apps' volume.
type Backend string

const (
	// BackendAuto lets New pick an available interface, preferring pactl.
	BackendAuto Backend = ""
	// BackendPactl selects the PulseAudio compat layer, which PipeWire also serves.
	BackendPactl Backend = "pactl"
	// BackendWpctl selects WirePlumber's own CLI, available on PipeWire systems
	// that ship no PulseAudio compatibility.
	BackendWpctl Backend = "wpctl"
)

// ErrNoBackend reports that no supported mixer CLI is on PATH. Callers warn and
// continue: ducking is never fatal.
var ErrNoBackend = errors.New("neither pactl nor wpctl found on PATH; cannot duck other audio")

// activeDucker is the duck currently applied by this process, or nil.
// Guarded by activeMu: the signal handler restores it, so it can change while
// the main goroutine is inside the mixer CLI.
var (
	activeMu     sync.Mutex
	activeDucker *Ducker
	// signalOnce guards the one-time signal wiring, so several Duck calls do
	// not stack handlers on the same channel.
	signalOnce sync.Once
)

func registerDucker(d *Ducker) {
	activeMu.Lock()
	activeDucker = d
	activeMu.Unlock()
	// SIGTERM and SIGINT exit without unwinding defers, which is how a killed
	// speak leaves the user's mixer ducked. Both restore before exiting: a
	// Ctrl-C that leaves the speakers quieter than the user set them is a bug
	// the user cannot see, and restoring is cheap next to that.
	signalOnce.Do(func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
		go func() {
			<-ch
			if d := takeDucker(); d != nil {
				_ = d.Restore()
			}
			os.Exit(exitOnSignal)
		}()
	})
}

func unregisterDucker(d *Ducker) {
	activeMu.Lock()
	if activeDucker == d {
		activeDucker = nil
	}
	activeMu.Unlock()
}

// takeDucker removes and returns the active duck.
func takeDucker() *Ducker {
	activeMu.Lock()
	d := activeDucker
	activeDucker = nil
	activeMu.Unlock()
	return d
}

// exitOnSignal is the status a signal-terminated run reports. 143 is the
// conventional SIGTERM exit (128 + 15).
const exitOnSignal = 143

// Ducker lowers and restores the volume of other applications' streams. Both
// methods are safe to call on a nil *Ducker so callers need no guard.
type Ducker struct {
	percent int
	engine  volumeEngine
	// undo funcs captured at Duck time in the order they were applied.
	undo []func() error
	// done reports whether Duck has run, so Restore stays idempotent.
	done bool
}

// volumeEngine is the one thing Duck and Restore need: snapshots and per-stream
// writes. Both real backends satisfy it through their engines, and tests do
// too, so the accessibility and rollback logic is tested rather than assumed.
type volumeEngine interface {
	snapshot() (map[string]int, error)
	set(id string, pct int) error
}

// New builds a Ducker that lowers other streams to percent of their own level.
// percent is clamped to [1,100]. BackendAuto prefers pactl and falls back to
// wpctl; when both are absent the Ducker still builds, and Duck later reports
// why it cannot apply rather than succeeding silently.
func New(b Backend, percent int) *Ducker {
	if percent < 1 {
		percent = 1
	}
	if percent > 100 {
		percent = 100
	}
	d := &Ducker{percent: percent}
	switch b {
	case BackendPactl:
		d.engine = pactlEngine()
	case BackendWpctl:
		d.engine = wpctlEngine()
	default:
		if lookPath("pactl") {
			d.engine = pactlEngine()
		} else if lookPath("wpctl") {
			d.engine = wpctlEngine()
		}
	}
	return d
}

// Percent returns the target level other streams are lowered to.
func (d *Ducker) Percent() int {
	if d == nil || d.percent == 0 {
		return DefDuckPercent
	}
	return d.percent
}

// engineBin names the mixer CLI in use. A test engine has no bin, so it reports
// the default (pactl) and its own ducking is driven by its fake operations.
func (d *Ducker) engineBin() string {
	if e, ok := d.engine.(*engine); ok && e.bin != "" {
		return e.bin
	}
	return "pactl"
}

// Unavailable reports why Duck would fail on this machine without touching it.
// It is nil when a usable backend and reachable server are present.
//
// An engine is only built when its CLI was on PATH, so a nil engine is the
// "no mixer CLI installed" case, and the clear sentinel is returned for it
// rather than the exec error the caller would otherwise see.
func (d *Ducker) Unavailable() error {
	if d == nil || d.engine == nil {
		return ErrNoBackend
	}
	if !lookPath(d.engineBin()) {
		return ErrNoBackend
	}
	if _, err := d.engine.snapshot(); err != nil {
		return fmt.Errorf("audio server not reachable: %w", err)
	}
	return nil
}

// Duck lowers other applications' audio to percent of their recorded level. It
// is a no-op when called twice, so two concurrent speak runs cannot double-apply
// a duck, and it never touches our own player's stream.
func (d *Ducker) Duck() error {
	if d == nil {
		return nil
	}
	if d.done {
		return nil
	}
	if d.engine == nil {
		return ErrNoBackend
	}
	// The engine is built when its CLI is on PATH, but a forced backend can be
	// requested directly, so confirm the binary is really runnable here. This is
	// what makes `--no-duck` and a PATH without pactl behave identically.
	if !lookPath(d.engineBin()) {
		return ErrNoBackend
	}
	levels, err := d.engine.snapshot()
	if err != nil {
		return fmt.Errorf("duck: %w", err)
	}
	d.done = true
	// A SIGTERM to `speak` would otherwise leave the user's mixer ducked: Go
	// exits on the signal without unwinding defers. The active duck is
	// registered so the handler can undo it, and unregistered by Restore.
	registerDucker(d)
	// A partial application must leave no pending duck: Duck returns an error,
	// and the caller's `defer d.Restore()` must still run. Undoing the streams
	// already written here, rather than leaving them to the caller, keeps the
	// "applied exactly once" invariant true in both the success and failure
	// paths.
	fail := func(err error) error {
		if restored := d.restoreAll(); restored != nil {
			return fmt.Errorf("duck: %v (restore also failed: %v)", err, restored)
		}
		return fmt.Errorf("duck: %w", err)
	}
	// Sorted iteration: Duck's half-applied state is then reproducible, so a
	// rollback during a failing mixer write always undoes the same streams.
	ids := make([]string, 0, len(levels))
	for id := range levels {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		lvl := levels[id]
		// Levels of 0 are reported by pactl/wpctl as muted rather than absent;
		// writing the duck to them is a real change, so no stream is skipped.
		want := scaleLevel(lvl, d.percent)
		if err := d.engine.set(id, want); err != nil {
			return fail(err)
		}
		d.undo = append(d.undo, restoreFunc(d.engine, id, lvl))
	}
	return nil
}

// Restore returns every stream lowered by Duck to its recorded level. The error
// is the first failure encountered: a partial restore still tries every stream.
func (d *Ducker) Restore() error {
	if d == nil || !d.done {
		return nil
	}
	err := d.restoreAll()
	d.done = false
	unregisterDucker(d)
	return err
}

// restoreAll runs the pending undo funcs.
func (d *Ducker) restoreAll() error {
	var first error
	for _, undo := range d.undo {
		if err := undo(); err != nil && first == nil {
			first = err
		}
	}
	d.undo = nil
	return first
}

// restoreFunc closes over the snapshot level so the restored value cannot drift
// with a later read.
func restoreFunc(e volumeEngine, id string, lvl int) func() error {
	return func() error {
		if lvl < minRestoredPercent {
			lvl = minRestoredPercent
		}
		return e.set(id, lvl)
	}
}

// scaleLevel computes the ducked level without a float round trip that could
// land one point off the truth: (pct*lvl)/100 rounded to nearest. The floor at
// minRestoredPercent keeps a very quiet other stream from being scaled to 0,
// which would silence it instead of ducking it.
func scaleLevel(lvl, pct int) int {
	scaled := (lvl*pct + 50) / 100
	if scaled < minRestoredPercent {
		return minRestoredPercent
	}
	return scaled
}

// engine adapts one mixer CLI to volumeEngine. The zero value is unusable;
// pactlEngine and wpctlEngine build the real ones.
type engine struct {
	// bin is the CLI this engine shells out to, for error messages.
	bin          string
	snapshotFunc func() (map[string]int, error)
	setFunc      func(id string, pct int) error
}

// snapshot and set are the volumeEngine methods; the funcs are kept in named
// fields only so the two constructors stay declarative.
func (e *engine) snapshot() (map[string]int, error) { return e.snapshotFunc() }

func (e *engine) set(id string, pct int) error { return e.setFunc(id, pct) }

// lookPath reports whether a binary exists on PATH. It is a variable so tests
// can hide both pactl and wpctl without rewriting the real PATH.
var lookPath = func(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func runCLI(name string, args ...string) ([]byte, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, firstLine(string(out)))
	}
	return out, nil
}

func firstLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

// --- pactl backend ---------------------------------------------------------

// pactlEngine prefers pactl's JSON listing. pactl prints
// "Invalid non-ASCII character" on stderr from its locale handling while still
// emitting valid JSON, so only the exit status carries failure and stdout is
// parsed strictly.
func pactlEngine() *engine {
	return &engine{
		bin: "pactl",
		snapshotFunc: func() (map[string]int, error) {
			out, err := exec.Command("pactl", "-f", "json", "list", "sink-inputs").Output()
			if err != nil {
				return nil, err
			}
			return parsePactl(out, os.Args[0])
		},
		setFunc: func(id string, pct int) error {
			_, err := exec.Command("pactl", "set-sink-input-volume", id, strconv.Itoa(pct)+"%").CombinedOutput()
			return err
		},
	}
}

// pactlStream is the subset of pactl's JSON we need. Volume is per channel, so
// the level is taken from one channel: pactl reports every channel of a mono
// or stereo stream at the same percent.
type pactlStream struct {
	Index int `json:"index"`
	// Applications whose streams must never be ducked: our own player.
	Properties struct {
		Binary string `json:"application.process.binary"`
	} `json:"properties"`
	Volume map[string]struct {
		ValuePercent string `json:"value_percent"`
	} `json:"volume"`
}

// parsePactl turns the JSON listing into stream id -> percent. Streams owned by
// this process are excluded, so our own playback is never ducked.
func parsePactl(data []byte, self string) (map[string]int, error) {
	var streams []pactlStream
	if err := json.Unmarshal(data, &streams); err != nil {
		return nil, err
	}
	selfBase := baseName(self)
	levels := make(map[string]int, len(streams))
	for _, s := range streams {
		if isOurBinary(s.Properties.Binary, selfBase) {
			continue
		}
		pct, ok := percentOf(s.Volume)
		if !ok {
			continue
		}
		levels[strconv.Itoa(s.Index)] = pct
	}
	return levels, nil
}

// percentOf reads the first channel's percent and parses the trailing %.
func percentOf(vol map[string]struct {
	ValuePercent string `json:"value_percent"`
}) (int, bool) {
	for _, ch := range vol {
		v := strings.TrimSuffix(strings.TrimSpace(ch.ValuePercent), "%")
		if v == "" {
			return 0, false
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

// isOurBinary matches our own binary name so a stream created by this command's
// player is left alone. process.binary is compared by basename; matching the
// display name instead would also exclude other apps using our player binary.
func isOurBinary(binary, selfBase string) bool {
	binary = strings.Trim(strings.TrimSpace(binary), `"`)
	binary = strings.TrimSuffix(strings.TrimSpace(binary), ".exe")
	return binary != "" && binary == selfBase
}

// --- wpctl backend ---------------------------------------------------------

// wpctlEngine mirrors pactl's structure for WirePlumber's CLI, which has no
// JSON output: stream ids come from the "Streams:" section of `wpctl status`
// and their levels from `wpctl get-volume`.
func wpctlEngine() *engine {
	return &engine{
		bin:          "wpctl",
		snapshotFunc: wpctlSnapshot,
		setFunc: func(id string, pct int) error {
			_, err := exec.Command("wpctl", "set-volume", id, strconv.Itoa(pct)+"%").CombinedOutput()
			return err
		},
	}
}

// wpctlSnapshot lists the playback stream ids on the default sink. `wpctl status`
// prints a box-drawing tree, so a stream row is a line whose first token is an
// integer; device, filter and source rows live in other sections and are skipped.
func wpctlSnapshot() (map[string]int, error) {
	out, err := exec.Command("wpctl", "status").CombinedOutput()
	if err != nil {
		return nil, err
	}
	return parseWpctlStreams(string(out), os.Args[0])
}

// wpctlInspect and wpctlVolume read one node through wpctl. They are variables
// so tests can feed canned output instead of talking to a live audio server.
var (
	wpctlInspect = func(id int) (string, error) {
		out, err := exec.Command("wpctl", "inspect", strconv.Itoa(id)).CombinedOutput()
		return string(out), err
	}
	wpctlVolume = func(id int) (int, bool) {
		out, err := exec.Command("wpctl", "get-volume", strconv.Itoa(id)).CombinedOutput()
		if err != nil {
			return 0, false
		}
		return parseWpctlVolume(string(out))
	}
)

// parseWpctlStreams is split out from the snapshot so tests can feed it canned
// status output, with the two readers above faked.
func parseWpctlStreams(status, self string) (map[string]int, error) {
	selfBase := baseName(self)
	levels := map[string]int{}
	inStreams := false
	for _, ln := range strings.Split(status, "\n") {
		trimmed := strings.TrimSpace(ln)
		if !inStreams {
			if strings.HasSuffix(trimmed, "Streams:") {
				inStreams = true
			}
			continue
		}
		id, ok := leadingInt(trimmed)
		if !ok {
			// A blank or indented sub-row: its ids belong to the stream above.
			continue
		}
		if isOurWpctlStream(id, selfBase) {
			continue
		}
		pct, ok := wpctlVolume(id)
		if !ok {
			continue
		}
		levels[strconv.Itoa(id)] = pct
	}
	return levels, nil
}

// parseWpctlVolume reads one node's level, parsing "Volume: 0.84" into a percent.
func parseWpctlVolume(out string) (int, bool) {
	for _, ln := range strings.Split(out, "\n") {
		_, v, ok := strings.Cut(strings.TrimSpace(ln), "Volume:")
		if !ok {
			continue
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil || f <= 0 || f > 1 {
			continue
		}
		return int(f*100 + 0.5), true
	}
	return 0, false
}

// isOurWpctlStream reports whether wpctl node id belongs to our own binary.
func isOurWpctlStream(id int, selfBase string) bool {
	out, err := wpctlInspect(id)
	if err != nil {
		return false
	}
	for _, ln := range strings.Split(out, "\n") {
		if wpctlBinaryOf(ln) == selfBase && selfBase != "" {
			return true
		}
	}
	return false
}

// wpctlBinaryOf reads `application.process.binary = "firefox-esr"` from an
// inspect line. The value must be split on "=" first: trimming quotes off the
// raw suffix leaves ` = "speak"`, which never matches.
func wpctlBinaryOf(ln string) string {
	_, v, ok := strings.Cut(strings.TrimSpace(ln), "application.process.binary")
	if !ok {
		return ""
	}
	_, v, ok = strings.Cut(v, "=")
	if !ok {
		return ""
	}
	v = strings.TrimSpace(v)
	v = strings.Trim(v, `"`)
	return strings.TrimSuffix(strings.TrimSpace(v), ".exe")
}

// leadingInt returns the integer that opens a wpctl status row, e.g. 44 in
// "44. Firefox". The row's leading whitespace is skipped, since status output
// indents every entry under its section heading.
func leadingInt(s string) (int, bool) {
	s = strings.TrimLeft(s, " \t")
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(s[:i])
	return n, err == nil
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, "/\\"); i >= 0 {
		return p[i+1:]
	}
	return p
}
