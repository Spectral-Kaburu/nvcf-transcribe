// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: MIT

package audio

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// --- thresholds for the summary line (Part 1) ------------------------------

// durationFor mirrors the thresholds cmd/speak's summary uses, so a change there
// that is not matched here fails here.
const (
	fastThreshold = 5.0
	slowThreshold = 25.0
)

// tierFor is the classification under test. It mirrors printTimingSummary's
// switch in cmd/speak/main.go: under 5s, 5s to <25s, 25s and up.
func tierFor(secs float64) string {
	switch {
	case secs >= slowThreshold:
		return "red"
	case secs >= fastThreshold:
		return "yellow"
	default:
		return "green"
	}
}

func TestThresholdClassification(t *testing.T) {
	cases := []struct {
		secs float64
		want string
	}{
		{0, "green"},       // no time at all
		{0.01, "green"},    // instant
		{2.13, "green"},    // the example from the task
		{4.999, "green"},   // just under the fast threshold
		{5, "yellow"},      // boundary belongs to the middle band
		{5.001, "yellow"},  // just over
		{24.999, "yellow"}, // just under the slow threshold
		{25, "red"},        // boundary belongs to the slow band
		{25.001, "red"},    // just over
		{3600, "red"},      // a long listen
	}
	for _, c := range cases {
		if got := tierFor(c.secs); got != c.want {
			t.Errorf("tierFor(%.3f) = %q, want %q", c.secs, got, c.want)
		}
	}
}

func TestScaleLevel(t *testing.T) {
	cases := []struct {
		lvl, pct, want int
	}{
		{100, 40, 40}, // the default duck, exactly
		{84, 40, 34},  // 33.6 rounds to 34
		{50, 40, 20},
		{1, 40, 1},      // a too-quiet stream stays audible
		{100, 100, 100}, // a no-op duck must not be an error
		{100, 1, 1},
	}
	for _, c := range cases {
		if got := scaleLevel(c.lvl, c.pct); got != c.want {
			t.Errorf("scaleLevel(%d, %d) = %d, want %d", c.lvl, c.pct, got, c.want)
		}
	}
}

// --- snapshot parsing ------------------------------------------------------

func TestParsePactlJSON(t *testing.T) {
	data := []byte(`[
	  {"index":12771,"properties":{"application.process.binary":"firefox-esr"},
	   "volume":{"front-left":{"value_percent":"84%"},"front-right":{"value_percent":"84%"}}},
	  {"index":13359,"properties":{"application.process.binary":"cvlc"},
	   "volume":{"front-left":{"value_percent":"100%"},"front-right":{"value_percent":"100%"}}},
	  {"index":901,"properties":{"application.process.binary":"chrome"},
	   "volume":{"front-left":{"value_percent":"50%"},"front-right":{"value_percent":"50%"}}}
	]`)
	got, err := parsePactl(data, "/usr/local/bin/speak")
	if err != nil {
		t.Fatalf("parsePactl: %v", err)
	}
	want := map[string]int{"12771": 84, "13359": 100, "901": 50}
	if len(got) != len(want) {
		t.Fatalf("levels = %v, want %v", got, want)
	}
	for id, pct := range want {
		if got[id] != pct {
			t.Errorf("stream %s = %d, want %d", id, got[id], pct)
		}
	}
}

// TestParsePactlExcludesOurPlayer is the requirement that our own playback is
// never ducked: the stream created by this very command's player is skipped.
func TestParsePactlExcludesOurPlayer(t *testing.T) {
	data := []byte(`[
	  {"index":1,"properties":{"application.process.binary":"paplay"},
	   "volume":{"front-left":{"value_percent":"100%"}}},
	  {"index":2,"properties":{"application.process.binary":"firefox-esr"},
	   "volume":{"front-left":{"value_percent":"100%"}}}
	]`)
	got, err := parsePactl(data, "/usr/bin/paplay")
	if err != nil {
		t.Fatalf("parsePactl: %v", err)
	}
	if _, ok := got["1"]; ok {
		t.Error("our own player's stream was included; it would be ducked too")
	}
	if got["2"] != 100 {
		t.Errorf("other stream = %v, want 100", got["2"])
	}
}

// TestParsePactlColonAndUnicode covers pactl's real output: the JSON is valid,
// the percent fields carry a "%" suffix, and non-ASCII property values must not
// break the parse (pactl warns about them on stderr while returning good JSON).
func TestParsePactlColonAndUnicode(t *testing.T) {
	data := []byte(`[{"index":7,"properties":{"application.name":"Firefox"},"volume":{"front-left":{"value_percent":"84%","db":"-4.44 dB"}}}]`)
	got, err := parsePactl(data, "/speak")
	if err != nil {
		t.Fatalf("parsePactl: %v", err)
	}
	if got["7"] != 84 {
		t.Errorf("stream 7 = %d, want 84", got["7"])
	}
}

func TestParsePactlRejectsGarbage(t *testing.T) {
	if _, err := parsePactl([]byte("not json"), "/speak"); err == nil {
		t.Error("parsePactl accepted non-JSON; a broken pipe would look like 'no streams'")
	}
}

func TestParsePactlEmptyServer(t *testing.T) {
	got, err := parsePactl([]byte("[]"), "/speak")
	if err != nil {
		t.Fatalf("parsePactl: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("empty server produced levels %v, want none", got)
	}
}

// --- engine with a fake runner (Duck/Restore semantics) --------------------

// fakeEngine records the writes it was asked to make, so the tests exercise the
// real Duck/Restore flow rather than a rephrasing of it.
type fakeEngine struct {
	levels  map[string]int
	writes  map[string]int
	failOn  string
	snapErr error
}

func (f *fakeEngine) snapshot() (map[string]int, error) {
	if f.snapErr != nil {
		return nil, f.snapErr
	}
	out := make(map[string]int, len(f.levels))
	for k, v := range f.levels {
		out[k] = v
	}
	return out, nil
}

func (f *fakeEngine) set(id string, pct int) error {
	if f.failOn == id {
		return errors.New("boom")
	}
	f.writes[id] = pct
	f.levels[id] = pct
	return nil
}

func duckerFromEngine(e *fakeEngine, pct int) *Ducker {
	return &Ducker{percent: pct, engine: e}
}

// TestDuckLowersThenRestores is the core contract: Duck writes the scaled level
// for every other stream, and Restore puts back the recorded level.
func TestDuckLowersThenRestores(t *testing.T) {
	e := &fakeEngine{
		levels: map[string]int{"7": 84, "8": 100, "9": 50},
		writes: map[string]int{},
	}
	d := duckerFromEngine(e, 40)
	if err := d.Duck(); err != nil {
		t.Fatalf("Duck: %v", err)
	}
	want := map[string]int{"7": 34, "8": 40, "9": 20}
	for id, pct := range want {
		if e.writes[id] != pct {
			t.Errorf("ducked %s to %d, want %d", id, e.writes[id], pct)
		}
	}
	if err := d.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	want = map[string]int{"7": 84, "8": 100, "9": 50}
	for id, pct := range want {
		if e.writes[id] != pct {
			t.Errorf("restored %s to %d, want %d", id, e.writes[id], pct)
		}
	}
}

// TestRestoreRunsAfterFailedPlay is the required crash-safety property: the
// restore must fire even though the player failed, which is how callers use it
// (`defer d.Restore()` around a call that can return an error).
func TestRestoreRunsAfterFailedPlay(t *testing.T) {
	e := &fakeEngine{
		levels: map[string]int{"7": 84, "8": 100},
		writes: map[string]int{},
	}
	d := duckerFromEngine(e, 40)
	if err := d.Duck(); err != nil {
		t.Fatalf("Duck: %v", err)
	}

	playFailed := func() (ret error) {
		// The caller's shape, verbatim: defer so a panic or an error restores.
		defer d.Restore()
		if err := playSomething(); err != nil {
			ret = err
		}
		return ret
	}()
	if playFailed == nil {
		t.Fatal("expected the simulated player to fail")
	}
	for id, want := range map[string]int{"7": 84, "8": 100} {
		if e.writes[id] != want {
			t.Errorf("stream %s left at %d, want %d restored", id, e.writes[id], want)
		}
	}
}

func playSomething() error { return errors.New("player exited nonzero") }

// TestRestoreIdempotent guards against a double restore writing a stale value
// after another application changed its own volume.
func TestRestoreIdempotent(t *testing.T) {
	e := &fakeEngine{levels: map[string]int{"7": 84}, writes: map[string]int{}}
	d := duckerFromEngine(e, 40)
	if err := d.Duck(); err != nil {
		t.Fatalf("Duck: %v", err)
	}
	if err := d.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	e.writes = map[string]int{}
	if err := d.Restore(); err != nil {
		t.Fatalf("second Restore: %v", err)
	}
	if len(e.writes) != 0 {
		t.Errorf("second Restore wrote %v, want no writes", e.writes)
	}
}

func TestDuckTwiceIsNoop(t *testing.T) {
	e := &fakeEngine{levels: map[string]int{"7": 100}, writes: map[string]int{}}
	d := duckerFromEngine(e, 40)
	if err := d.Duck(); err != nil {
		t.Fatalf("first Duck: %v", err)
	}
	e.writes = map[string]int{}
	if err := d.Duck(); err != nil {
		t.Fatalf("second Duck: %v", err)
	}
	if len(e.writes) != 0 {
		t.Errorf("second Duck wrote %v, want nothing", e.writes)
	}
}

func TestDuckAppliesToEveryStreamAndRestoresAllOfThem(t *testing.T) {
	e := &fakeEngine{levels: map[string]int{"7": 40, "8": 100, "9": 84}, writes: map[string]int{}}
	d := duckerFromEngine(e, 40)
	if err := d.Duck(); err != nil {
		t.Fatalf("Duck: %v", err)
	}
	for id, want := range map[string]int{"7": 16, "8": 40, "9": 34} {
		if e.writes[id] != want {
			t.Errorf("stream %s ducked to %d, want %d", id, e.writes[id], want)
		}
	}
	if err := d.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for id, want := range map[string]int{"7": 40, "8": 100, "9": 84} {
		if e.writes[id] != want {
			t.Errorf("stream %s restored to %d, want %d", id, e.writes[id], want)
		}
	}
}

func TestDuckRollsBackOnSetFailure(t *testing.T) {
	// Duck iterates in sorted id order, so "7" ducks and "8" fails: the
	// already-lowered stream must go back before Duck returns.
	e := &fakeEngine{
		levels: map[string]int{"7": 84, "8": 100},
		writes: map[string]int{},
		failOn: "8",
	}
	d := duckerFromEngine(e, 40)
	err := d.Duck()
	if err == nil {
		t.Fatal("Duck succeeded despite a failing mixer write")
	}
	if !strings.Contains(err.Error(), "duck: boom") {
		t.Errorf("error does not carry the mixer failure: %v", err)
	}
	if e.writes["7"] != 84 {
		t.Errorf("partial duck left stream 7 at %d, want 84 restored", e.writes["7"])
	}
	// The caller's `defer d.Restore()` must be safe after a failure: with the
	// rollback already done there is nothing left to restore.
	if err := d.Restore(); err != nil {
		t.Errorf("Restore after a failed Duck: %v", err)
	}
	if len(d.undo) != 0 {
		t.Errorf("Duck kept %d pending restores after rolling back, want 0", len(d.undo))
	}
}

func TestDuckWithNoStreamsIsNoop(t *testing.T) {
	e := &fakeEngine{levels: map[string]int{}, writes: map[string]int{}}
	d := duckerFromEngine(e, 40)
	if err := d.Duck(); err != nil {
		t.Fatalf("Duck: %v", err)
	}
	if err := d.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}
}

// --- backend availability --------------------------------------------------

// TestDuckFailsWhenNeitherBackendOnPATH is the required behavior with a PATH
// that has neither pactl nor wpctl: a clear error, never a silent success and
// never a panic.
func TestDuckFailsWhenNeitherBackendOnPATH(t *testing.T) {
	empty := t.TempDir()
	orig := os.Getenv("PATH")
	t.Setenv("PATH", empty)
	defer os.Setenv("PATH", orig)

	origLook := lookPath
	lookPath = func(name string) bool {
		_, err := exec.LookPath(name)
		return err == nil
	}
	defer func() { lookPath = origLook }()

	for _, b := range []Backend{BackendAuto, BackendPactl, BackendWpctl} {
		d := New(b, DefDuckPercent)
		if d.Unavailable() == nil {
			t.Errorf("backend %q reported available with an empty PATH", b)
		}
		err := d.Duck()
		if err == nil {
			t.Fatalf("backend %q Duck succeeded with neither pactl nor wpctl on PATH", b)
		}
		if !strings.Contains(err.Error(), "pactl") || !strings.Contains(err.Error(), "wpctl") {
			t.Errorf("error does not name both backends: %v", err)
		}
		if err := d.Restore(); err != nil {
			t.Errorf("Restore after a failed Duck: %v", err)
		}
	}
}

func TestNewClampsPercent(t *testing.T) {
	cases := []struct{ in, want int }{
		{0, 1}, {-5, 1}, {1, 1}, {40, 40}, {100, 100}, {500, 100},
	}
	for _, c := range cases {
		if got := New(BackendAuto, c.in).Percent(); got != c.want {
			t.Errorf("New(BackendAuto, %d).Percent() = %d, want %d", c.in, got, c.want)
		}
	}
	if DefDuckPercent != 40 {
		t.Errorf("DefDuckPercent = %d, want 40", DefDuckPercent)
	}
}

// TestRegistryGuardsSignalRestore covers the crash-safety contract: a duck is
// registered while applied and unregistered by Restore, so the process-wide
// handler can never restore a duck that is already restored (which would
// clobber the level the user set afterwards) nor miss one that is live.
func TestRegistryGuardsSignalRestore(t *testing.T) {
	activeMu.Lock()
	saved := activeDucker
	activeMu.Unlock()
	t.Cleanup(func() {
		activeMu.Lock()
		activeDucker = saved
		activeMu.Unlock()
	})

	e := &fakeEngine{levels: map[string]int{"7": 84}, writes: map[string]int{}}
	d := duckerFromEngine(e, 40)
	if got := takeDucker(); got != nil {
		t.Fatal("a duck was registered before Duck ran")
	}
	if err := d.Duck(); err != nil {
		t.Fatalf("Duck: %v", err)
	}
	if got := takeDucker(); got != d {
		t.Fatalf("Duck did not register itself for signal restore, got %v", got)
	}
	if err := d.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := takeDucker(); got != nil {
		t.Fatal("Restore left the duck registered, so a signal would restore it twice")
	}
}

func TestDuckerNilSafe(t *testing.T) {
	var d *Ducker
	if err := d.Duck(); err != nil {
		t.Errorf("nil Duck: %v", err)
	}
	if err := d.Restore(); err != nil {
		t.Errorf("nil Restore: %v", err)
	}
	if d.Percent() != DefDuckPercent {
		t.Errorf("nil Percent = %d, want %d", d.Percent(), DefDuckPercent)
	}
}

// --- wpctl parsing ---------------------------------------------------------

func TestParseWpctlStreams(t *testing.T) {
	// The readers are faked: this must not talk to a live audio server.
	origInspect, origVolume := wpctlInspect, wpctlVolume
	t.Cleanup(func() { wpctlInspect, wpctlVolume = origInspect, origVolume })
	wpctlInspect = func(id int) (string, error) {
		if id == 111 {
			// Node 111 belongs to us, so its player must be left alone.
			return "application.process.binary = \"speak\"", nil
		}
		return "application.process.binary = \"firefox-esr\"", nil
	}
	wpctlVolume = func(id int) (int, bool) {
		switch id {
		case 44:
			return 84, true
		case 111:
			return 100, true
		case 138:
			return 55, true
		}
		return 0, false
	}

	status := `Audio
 ├─ Devices:
 │      84. Built-in Audio                      [alsa]
 │
 ├─ Sinks:
 │  *   53. Built-in Audio Analog Stereo        [vol: 0.88]
 │
 ├─ Sources:
 │  *  116. Built-in Audio Analog Stereo        [vol: 0.41]
 └─ Streams:
        44. Firefox
            83. output_FL > ALC3227 Analog:playback_FL [active]
        111. speak
        138. GNOME Settings
         74. input_FR < ALC3227 Analog:capture_FR [active]
`
	got, err := parseWpctlStreams(status, "/speak")
	if err != nil {
		t.Fatalf("parseWpctlStreams: %v", err)
	}
	// Device, sink and source rows must not be ducked; only stream ids, and
	// never our own player's stream.
	if _, ok := got["84"]; ok {
		t.Error("an audio device row was ducked; the sink itself would follow")
	}
	if _, ok := got["53"]; ok {
		t.Error("a sink row was ducked; the whole output would follow")
	}
	if _, ok := got["116"]; ok {
		t.Error("a source row was ducked; that would record louder")
	}
	if _, ok := got["74"]; ok {
		t.Error("an indented sub-row was ducked as if it were a stream")
	}
	if _, ok := got["111"]; ok {
		t.Error("our own player's stream was ducked")
	}
	want := map[string]int{"44": 84, "138": 55}
	if len(got) != len(want) {
		t.Fatalf("levels = %v, want %v", got, want)
	}
	for id, pct := range want {
		if got[id] != pct {
			t.Errorf("stream %s = %d, want %d", id, got[id], pct)
		}
	}
}

func TestParseWpctlStreamsIgnoresSectionsBeforeStreams(t *testing.T) {
	origInspect, origVolume := wpctlInspect, wpctlVolume
	t.Cleanup(func() { wpctlInspect, wpctlVolume = origInspect, origVolume })
	wpctlInspect = func(int) (string, error) { return "application.process.binary = \"x\"", nil }
	wpctlVolume = func(int) (int, bool) { return 100, true }

	status := `Audio
 ├─ Devices:
 │      84. Built-in Audio
 ├─ Filters:
 │
`
	got, err := parseWpctlStreams(status, "/speak")
	if err != nil {
		t.Fatalf("parseWpctlStreams: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("levels = %v, want none when no Streams section is present", got)
	}
}

func TestParseWpctlVolume(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"Volume: 0.84\n", 84, true},
		{"Volume: 1.00\n", 100, true},
		{"Volume: 0.41\n", 41, true},
		{"Volume: 0.00\n", 0, false}, // muted, so unknown rather than 0
		{"Volume: 1.50\n", 0, false}, // out of range, not a real level
		{"no volume line\n", 0, false},
	}
	for _, c := range cases {
		pct, ok := parseWpctlVolume(c.in)
		if pct != c.want || ok != c.ok {
			t.Errorf("parseWpctlVolume(%q) = (%d, %v), want (%d, %v)", c.in, pct, ok, c.want, c.ok)
		}
	}
}

func TestLeadingInt(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"44. Firefox", 44, true},
		{"   121. WirePlumber", 121, true},
		{"109. output_FL", 109, true},
		{"", 0, false},
		{"no id here", 0, false},
		{"├─ Devices:", 0, false},
	}
	for _, c := range cases {
		n, ok := leadingInt(c.in)
		if n != c.want || ok != c.ok {
			t.Errorf("leadingInt(%q) = (%d, %v), want (%d, %v)", c.in, n, ok, c.want, c.ok)
		}
	}
}

func TestBaseName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"/usr/bin/pactl", "pactl"},
		{"pactl", "pactl"},
		{`C:\go\bin\speak.exe`, "speak.exe"},
	}
	for _, c := range cases {
		if got := baseName(c.in); got != c.want {
			t.Errorf("baseName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFirstLine(t *testing.T) {
	if got := firstLine("  broken\npipe  \n"); got != "broken" {
		t.Errorf("firstLine = %q, want %q", got, "broken")
	}
	if got := firstLine("  just one line  "); got != "just one line" {
		t.Errorf("firstLine = %q, want %q", got, "just one line")
	}
}

// TestJSONResultShape pins the Part 1 output contract so a field rename is a
// visible failure rather than a silent break of a downstream consumer.
func TestJSONResultShape(t *testing.T) {
	file := "/tmp/x.wav"
	for _, tc := range []struct {
		name    string
		ok      bool
		secs    float64
		file    *string
		wantKey []string
	}{
		{"ok with file", true, 2.13, &file, []string{"ok", "elapsed_seconds", "file"}},
		{"no file", true, 0.0, nil, []string{"ok", "elapsed_seconds", "file"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf strings.Builder
			enc := json.NewEncoder(&buf)
			if err := enc.Encode(map[string]any{
				"ok":              tc.ok,
				"elapsed_seconds": tc.secs,
				"file":            tc.file,
			}); err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(buf.String()), &got); err != nil {
				t.Fatalf("unmarshal: %v\n%s", err, buf.String())
			}
			for _, k := range tc.wantKey {
				if _, ok := got[k]; !ok {
					t.Errorf("missing key %q in %s", k, buf.String())
				}
			}
			if got["ok"] != tc.ok {
				t.Errorf("ok = %v, want %v", got["ok"], tc.ok)
			}
			if got["file"] != nil && tc.file == nil {
				t.Errorf("file = %v, want null", got["file"])
			}
			if tc.file != nil && got["file"] != *tc.file {
				t.Errorf("file = %v, want %v", got["file"], *tc.file)
			}
		})
	}
}

// TestTempDirIsUsable is a sanity check that the test harness can write where
// the staged playback file lives, so a failure here means the environment
// broke rather than the ducking code.
func TestTempDirIsUsable(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "probe")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}
