# transcribe / speak

Static Go clients for NVIDIA Riva ASR and TTS on NVCF (NVIDIA Cloud Functions).
Both are drop-in replacements for the repo's Python wrappers, plus more output
formats.

## Install

```sh
make install          # -> ~/.local/bin/{transcribe,speak,boost}
```

Credentials are read from `.env` (binary directory, then `$HOME`, then CWD; the
shell always wins). ASR and TTS are separate NVCF deployments, so they take
separate function IDs — one `.env` can configure both:

```
# Shared
NVCF_API_KEY=nvapi-...
# NVCF_SERVER=grpc.nvcf.nvidia.com:443

# Per service
NVCF_ASR_FUNCTION_ID=...
NVCF_TTS_FUNCTION_ID=first-function-id,second-function-id
NVCF_ASR_LANGUAGE=en-US
NVCF_TTS_LANGUAGE=en-US
NVCF_TTS_VOICE=English-US.Female-1
```

Flags override the environment. Legacy names still work: `NVCF_FUNCTION_ID`
(reads as the ASR function), `NGC_API_KEY`, `DEFAULT_LANGUAGE`.

## Usage

```sh
transcribe audio.wav
transcribe meeting.wav --word-time-offsets
transcribe interview.wav --diarization
transcribe call.wav --json > out.json
transcribe ~/notes/*.wav --quiet        # transcripts only, pipeline-friendly
```

`--help` prints the full flag reference.

## Persistent word boosting

`transcribe` automatically loads phrases from
`$XDG_CONFIG_HOME/spectrestt/boost_words.json`, or
`~/.config/spectrestt/boost_words.json` when `XDG_CONFIG_HOME` is unset. Use
`boost` to manage that file:

```sh
boost wakeword                        # shorthand, default score: 5
boost "hey assistant" --score 30      # shorthand with explicit score
boost add kubernetes --score 25       # explicit add form also works
boost list
boost remove wakeword
boost clear
```

`boost <word or phrase>` is shorthand for `boost add <word or phrase>`. Use the
explicit `add` form when the phrase itself is a command name such as `list` or
`clear`.

No wrapper or extra `transcribe` flag is needed. Explicit `--boosted-lm-words`
phrases are added to the stored phrases. Without an explicit
`--boosted-lm-score`, the highest stored score is used; an explicit score takes
precedence. A missing file leaves transcription unchanged, while malformed or
unreadable configuration is reported before any request is sent.

## Output

Default is one bordered panel per passage with its transcript and a raw,
four-decimal `Confidence:` line, then a timing line on stderr. Long audio is
recognized as several passages: each `SpeechRecognitionResult` the endpoint
returns becomes one panel and confidence line, in order.

- `--word-time-offsets` / `--diarization` add per-word lines under each passage,
  including four-decimal word confidence.
- `--json` emits one object per passage:

```json
{
  "file": "lecture.wav",
  "elapsed_ms": 6041,
  "passages": [
    {
      "transcript": "What is natural language processing?",
      "confidence": 0.875,
      "channel_tag": 1,
      "audio_processed": 16
    }
  ],
  "transcript": "What is natural language processing?"
}
```

Passage `confidence` is the top alternative's raw Riva score. Its scale and
meaning are model-dependent; it is not a percentage. Riva uses `0.0` to mean
that confidence was not supplied, and the CLI preserves that sentinel in normal
and JSON output.

`transcript` is all passages joined. Per-passage `words` appear only when
`--word-time-offsets` or `--diarization` is set — the endpoint returns word
timings whether or not they were asked for, so including them by default would
turn `--json` into a word dump.

- `--quiet` prints bare transcripts, one per passage.

## Exit codes

| Code | Meaning |
|------|---------|
| 0 | all files transcribed |
| 1 | transcription failed |
| 2 | bad input (missing file, bad flag, no credentials, non-mon PCM) |
| 3 | endpoint unreachable |
| 4 | request rejected (no such model/language, ...) |

Batch runs attempt every file; the returned code is the most specific failure.

## Layout

```
cmd/transcribe/    CLI: flag parsing, help, output rendering
cmd/boost/         Persistent boost word manager
internal/boost/    Shared boost word JSON storage
internal/riva/     gRPC client + generated Riva ASR stubs (common/riva/proto)
internal/audio/    WAV header/payload parsing
internal/config/   .env loading
internal/ui/       lipgloss theme, TTY detection, wrapping
```

Regenerate stubs with `make proto`.

## speak (text to speech)

```sh
speak --list-voices                                    # what this endpoint has
speak --voice Chatterbox-Multilingual.en-US.Male --text "hello world"  # speaks aloud
speak --text "hello" --output keep.wav                 # also save the audio
speak --text "hello" --no-play --output only.wav       # save, don't play
speak --text_file script.txt --output audiobook.wav    # file of lines, saved
speak --stdout --text "System message." | aplay        # pipe audio out
```

Audio is **played automatically** — the audio is meant to be heard. It is **not
saved** unless `--output` is given, in which case it is both saved and played.
`--no-play` saves without playing. `--stdout` pipes the audio out and neither
saves nor plays. Since playback happens through a CLI player, it needs one of
those commands on `PATH` (see below).

Flags mirror `scripts/tts/talk.py`: `--text`, `--text_file`, `--voice`,
`-o/--output`, `--sample-rate-hz`, `--encoding`, `--custom-dictionary`,
`--word-time-offsets`, `--stream`, `--custom-configuration`, `--zero-shot-*`.
`--list-voices` prints the same JSON shape as `talk.py --list-voices`. Two
supersets over talk.py: positional text, and `--stdout` for piping audio into a
player or another process.

`NVCF_TTS_FUNCTION_ID` and `--function-id` accept ordered comma-separated IDs;
whitespace and empty entries are discarded, and exact duplicates are removed
while preserving the first occurrence. Listing merges and deduplicates voices
across the configured endpoints. If only some catalogs fail, their errors go to
stderr after the successful JSON and the exit code is 0. An explicitly selected
voice is synthesized through the first catalog that advertises its exact full
name; the first configured ID wins duplicate-voice ties. With no voice selected,
the first ID is used with its server-side default voice.

Output is a WAV file for `LINEAR_PCM` (the default) — byte-identical to what
Python's `wave` module writes, so it plays everywhere talk.py's output does.
Compressed encodings (`FLAC`, `OGGOPUS`, `ALAW`, `MULAW`) are written verbatim
since they are already container/codec streams.

### Playing audio back

Playback is enabled by default; `--no-play` disables it. The external player
is chosen in this order:

| Player | Chosen when | Notes |
|---|---|---|
| `pw-play` | installed and encoding is `LINEAR_PCM` | Native PipeWire route |
| `paplay` | installed and encoding is `LINEAR_PCM` | PulseAudio compatibility fallback |
| `ffplay` | installed, any encoding | Handles FLAC/OGGOPUS/ALAW/MULAW too |
| `cvlc` | installed, any encoding | Headless flags are passed |
| `aplay`, `play` | installed | Pure ALSA / SoX |

If the player exits unsuccessfully, `speak` prints every player diagnostic to
stderr and exits with status 1. Audio already written with `--output` is kept.
A successful player exit confirms that the stream was accepted; it cannot
detect a muted, disconnected, or incorrectly routed output device.

Compressed encodings skip `paplay`/`pw-play`, which cannot decode them — the
selection fails with a clear message instead of invoking a player that would
error. `--player NAME` overrides the auto-detection. Spawning a CLI player keeps
this binary free of cgo audio bindings, so it works across ALSA, PulseAudio and
PipeWire with no compile-time linkage; the trade-off is that it needs one of
those commands on `PATH` rather than speaking to the audio device directly.

Exit codes are shared with `transcribe`.

## Notes

- Unlike the Python wrapper, this binary speaks gRPC directly instead of shelling
  out to `python -m scripts.asr.transcribe_file_offline`, so it needs no venv,
  no riva-client package, and no Python at runtime.
- WAV input is required unless `--raw` is given: the Riva endpoint accepts raw
  LINEAR_PCM, and mono is validated up front so a bad file costs no request.
- `--diarization` implies `--word-time-offsets`, matching the Python client.
- Color is disabled automatically when stdout is not a TTY, when `NO_COLOR` is
  set, or with `--no-color`.