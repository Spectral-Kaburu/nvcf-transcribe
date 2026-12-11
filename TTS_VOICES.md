# TTS voice and emotion routing

This document maps assistant situations to the voices exposed by the configured
NVIDIA TTS deployments. Use it to build a resolver that accepts an optional
emotion tag at the end of a response, removes the tag from the spoken text, and
selects an exact catalog voice.

Voice names are case-sensitive. The catalogs in this document were obtained
from the live deployments with `speak --list-voices`.

## Default behavior

- With no emotion tag, use the normal voice: `Magpie-Multilingual.EN-US.Mia`.
- With `[emotion:neutral]`, use `Magpie-Multilingual.EN-US.Leo.Neutral`; the
  reviewed Mia.Neutral was too soft and hard to hear.
- Keep the response language unchanged. Do not route English text through an
  `ES-US`, `FR-FR`, or another locale's voice merely to obtain an emotion.
- An emotion tag may change the speaker when the preferred speaker does not
  offer that emotion. Emotional intent takes priority over speaker continuity.
- Never send the annotation to the TTS service as spoken text.
- If neither the requested emotion nor a documented fallback exists in the
  response locale, use that locale's normal/base voice.

## Annotation contract

Append at most one tag after the response text:

```text
The deployment is complete. [emotion:happy]
The command failed; no files were changed. [emotion:fearful]
Please wait while I check the configuration. [emotion:neutral]
Immediate attention is required. [emotion:angry]
```

Canonical tags are:

| Tag | Intended delivery |
|---|---|
| `neutral` | Explicitly neutral; otherwise the same situations as no tag |
| `calm` | Very soft, soothing, relaxed; suitable for bedtime and wind-down speech |
| `happy` | Positive, pleased, celebratory |
| `pleasant_surprised` | Pleasantly surprised or delighted |
| `angry` | Forceful or urgent, without making the wording abusive |
| `fearful` | Worried, alarmed, or warning about failure/danger |
| `sad` | Apologetic, disappointed, or empathetic |

An implementation may accept `surprised` as an alias for `pleasant_surprised`
and `urgent` as an alias for `angry`. Store or emit the canonical names.

Only a recognized tag at the very end of the string is control metadata. Strip
it and surrounding trailing whitespace before synthesis. Unknown or malformed
tags select the normal voice and are not interpreted as emotions.

## Situation mapping

| Assistant situation | Emotion | Preferred EN-US voice |
|---|---|---|
| Ordinary answer, normal conversation, status without urgency | No tag | `Magpie-Multilingual.EN-US.Mia` |
| Explicitly neutral announcement | `neutral` | `Magpie-Multilingual.EN-US.Leo.Neutral` |
| Help, instructions, explanations, patience, waiting/progress | `neutral` | `Magpie-Multilingual.EN-US.Leo` |
| Alternate help with a more characterful delivery | `neutral` | `Magpie-Multilingual.EN-US.Aria` at 0.9 playback speed |
| Character voice or dramatic persona | `neutral` | `Magpie-Multilingual.EN-US.Aria.Neutral` |
| Bedtime speech, relaxation, sleep stories, quiet wind-down | `calm` | `Magpie-Multilingual.EN-US.Mia.Calm`, only during its allowed time window |
| Alternate bedtime storytelling | `calm` | `Magpie-Multilingual.EN-US.Leo.Calm` |
| Successful command, completed task, good news, thanks | `happy` | `Magpie-Multilingual.EN-US.Jason.Happy` (provisional) |
| Delightful discovery or unexpectedly good result | `pleasant_surprised` | No EN-US variant; fall back to `happy` |
| Urgent action, severe warning, immediate attention required | `angry` | `Magpie-Multilingual.EN-US.Mia.Angry` |
| Alternate urgent delivery | `angry` | `Magpie-Multilingual.EN-US.Leo.Angry` |
| Failed command, danger, alarming result, feared data loss | `fearful` | `Magpie-Multilingual.EN-US.Sofia.Fearful` (provisional) |
| Alternate worried/urgent failure delivery | `fearful` | `Magpie-Multilingual.EN-US.Ray.Fearful` (provisional) |
| Sad storytelling, apology, or non-urgent failure | `sad` | `Magpie-Multilingual.EN-US.Mia.Sad` |
| Uncertainty without danger | `neutral` | `Magpie-Multilingual.EN-US.Leo.Neutral` |

Do not use `fearful` for every minor error. Reserve it for failures or risks
that benefit from an alarmed delivery; use `sad` for disappointment and
`neutral` for recoverable, routine problems. Reserve `calm` for deliberately
soft bedtime or relaxation delivery, not ordinary assistance.

### Mia.Calm time window

`Magpie-Multilingual.EN-US.Mia.Calm` is restricted to the local-time overnight
window **22:30 inclusive through 07:00 exclusive**. Equivalently, allow it when
`minutes_since_midnight >= 1350 || minutes_since_midnight < 420`.

- At 22:30, Mia.Calm becomes eligible.
- At 07:00, it is deactivated; do not select it for morning output.
- Outside this window, a request for calm Mia falls back to
  `Magpie-Multilingual.EN-US.Leo.Neutral`.
- This gate applies to assistant-response routing, not to manually auditioning
  the voice in the reviewer. Other speakers' Calm variants are not changed by
  this Mia-specific preference.

## EN-US review snapshot

This snapshot incorporates the 20 Magpie EN-US voices with playback records in
`scripts/tts/en_us_voice_reviews.json`. Entries below omit the common
`Magpie-Multilingual.` prefix. Empty categories or thoughts mean the voice was
auditioned but remains unclassified; they do not mean the voice was rejected.

| Voice | User review so far | Routing decision |
|---|---|---|
| `EN-US.Aria` | Help and character; a little fast, potentially 0.9 speed. | Alternate help voice at 0.9 playback speed. |
| `EN-US.Aria.Angry` | Played once; no classification yet. | Unassigned. |
| `EN-US.Aria.Calm` | Played once; no classification yet. | Unassigned. |
| `EN-US.Aria.Neutral` | Character; “found the character voice.” | Preferred character/dramatic persona. |
| `EN-US.Aria.Sad` | Played once; no classification yet. | Unassigned. |
| `EN-US.Jason` | Played once; no classification yet. | Unassigned. |
| `EN-US.Jason.Angry` | “Kinda tough to place a finger on this.” | Do not prefer while its role is unclear. |
| `EN-US.Jason.Calm` | Played once; no classification yet. | Unassigned. |
| `EN-US.Jason.Happy` | Played once; no classification yet. | Provisional success/happy voice pending review. |
| `EN-US.Jason.Neutral` | Played once; no classification yet. | Unassigned. |
| `EN-US.Leo` | Categorized for help. | Preferred help and explanation voice. |
| `EN-US.Leo.Angry` | Categorized as urgent. | Alternate urgent voice. |
| `EN-US.Leo.Calm` | Bedtime and storytelling. | Alternate bedtime storyteller. |
| `EN-US.Leo.Neutral` | Normal and character. | Preferred explicit-neutral voice; also suitable for character delivery. |
| `EN-US.Leo.Sad` | Played once; no classification yet. | Unassigned. |
| `EN-US.Mia` | Normal; flat but suitable as the default. | Remains the untagged default. |
| `EN-US.Mia.Angry` | Urgent; terse, sharp, and very fast. | Preferred urgent voice; note that its fast delivery may need a speed adjustment after further testing. |
| `EN-US.Mia.Calm` | Bedtime and storytelling. | Overnight-only bedtime voice, 22:30–07:00 local time. |
| `EN-US.Mia.Neutral` | Soft, hard to hear, and not advised. | Do not use for help or general neutral routing. |
| `EN-US.Mia.Sad` | Sad storytelling; potentially useful for failure. | Sad storytelling, apologies, and non-urgent failure. |

Only Aria base has a concrete playback-speed recommendation so far: **0.9**.
Mia.Angry was also observed to be very fast, but no exact replacement speed has
been reviewed yet. Unreviewed voices keep their catalog classifications without
becoming new preferred routes.

## Fallback order

Try each step only in the requested response locale:

| Requested emotion | Fallback order |
|---|---|
| `neutral` | Explicit `.Neutral` variant → base voice |
| `calm` | `Calm` → explicit `Neutral` → base voice |
| `happy` | `Happy` → `PleasantSurprised` → base voice |
| `pleasant_surprised` | `PleasantSurprised` → `Happy` → base voice |
| `angry` | `Angry` → explicit `Neutral` → base voice |
| `fearful` | `Fearful` → `Sad` → base voice |
| `sad` | `Sad` → explicit `Neutral` → base voice |

If a preferred speaker lacks the requested variant, try another speaker in the
same locale before moving down the fallback chain. For example, EN-US Mia has
no `Fearful` variant, so a fearful Mia preference resolves to Sofia or Ray in
`Fearful`, not to neutral Mia.

## Magpie voice catalog

The tables below cover every voice returned by the Magpie deployment. Entries
omit the common `Magpie-Multilingual.` prefix. For example, table entry
`EN-US.Mia.Angry` means the exact voice ID
`Magpie-Multilingual.EN-US.Mia.Angry`.

A base voice is suitable for normal speech when no suitable emotional variant
exists. A dash means the deployment exposed no voice in that category.

### Base voices and explicit neutral variants

| Locale | Base/normal voices | Explicit `.Neutral` variants |
|---|---|---|
| EN-US | `EN-US.Mia`, `EN-US.Jason`, `EN-US.Aria`, `EN-US.Leo`, `EN-US.Sofia`, `EN-US.Ray`, `EN-US.Diego`, `EN-US.Pascal`, `EN-US.Isabela`, `EN-US.Louise` | `EN-US.Mia.Neutral`, `EN-US.Jason.Neutral`, `EN-US.Aria.Neutral`, `EN-US.Leo.Neutral`, `EN-US.Sofia.Neutral`, `EN-US.Ray.Neutral` |
| ES-US | `ES-US.Isabela`, `ES-US.Diego`, `ES-US.Ray`, `ES-US.Jason`, `ES-US.Leo`, `ES-US.Pascal`, `ES-US.Mia`, `ES-US.Sofia`, `ES-US.Aria`, `ES-US.Louise` | `ES-US.Isabela.Neutral`, `ES-US.Diego.Neutral` |
| FR-FR | `FR-FR.Louise`, `FR-FR.Pascal`, `FR-FR.Ray`, `FR-FR.Jason`, `FR-FR.Leo`, `FR-FR.Diego`, `FR-FR.Mia`, `FR-FR.Sofia`, `FR-FR.Aria`, `FR-FR.Isabela` | `FR-FR.Pascal.Neutral` |
| DE-DE | `DE-DE.Pascal`, `DE-DE.Mia`, `DE-DE.Diego`, `DE-DE.Jason`, `DE-DE.Ray`, `DE-DE.Leo`, `DE-DE.Sofia`, `DE-DE.Isabela`, `DE-DE.Aria`, `DE-DE.Louise` | — |
| ZH-CN | `ZH-CN.HouZhen`, `ZH-CN.Siwei`, `ZH-CN.Diego`, `ZH-CN.Pascal`, `ZH-CN.Long`, `ZH-CN.Jason`, `ZH-CN.Isabela`, `ZH-CN.Louise` | — |
| VI-VN | `VI-VN.Long`, `VI-VN.Jason`, `VI-VN.Louise`, `VI-VN.Pascal`, `VI-VN.Isabela`, `VI-VN.Siwei`, `VI-VN.Ray`, `VI-VN.Sofia`, `VI-VN.Mia`, `VI-VN.Phung` | — |
| IT-IT | `IT-IT.Isabela`, `IT-IT.Pascal`, `IT-IT.Diego`, `IT-IT.Jason`, `IT-IT.Ray`, `IT-IT.Leo`, `IT-IT.Mia`, `IT-IT.Sofia`, `IT-IT.Louise` | — |
| HI-IN | `HI-IN.Siwei`, `HI-IN.Leo`, `HI-IN.Sofia`, `HI-IN.Pascal`, `HI-IN.Isabela`, `HI-IN.Aria`, `HI-IN.Louise`, `HI-IN.Diego`, `HI-IN.Long`, `HI-IN.HouZhen`, `HI-IN.Jason` | — |
| JA-JP | `JA-JP.HouZhen`, `JA-JP.Louise`, `JA-JP.Isabela`, `JA-JP.Ray`, `JA-JP.Pascal`, `JA-JP.Long`, `JA-JP.Jason`, `JA-JP.Siwei` | — |
| KO-KR | `KO-KR.Louise`, `KO-KR.Aria`, `KO-KR.Pascal`, `KO-KR.Diego`, `KO-KR.Ray`, `KO-KR.HouZhen`, `KO-KR.Phung` | — |
| AR-XA | `AR-XA.Sofia`, `AR-XA.Ray`, `AR-XA.Jason` | — |
| PT-BR | `PT-BR.Diego`, `PT-BR.Louise`, `PT-BR.Isabela` | — |

### Emotional variants

| Locale | Calm/bedtime | Happy/success | Pleasant surprise | Angry/urgent | Fearful/failure | Sad/apology |
|---|---|---|---|---|---|---|
| EN-US | `EN-US.Mia.Calm`, `EN-US.Jason.Calm`, `EN-US.Aria.Calm`, `EN-US.Leo.Calm`, `EN-US.Sofia.Calm`, `EN-US.Ray.Calm` | `EN-US.Jason.Happy` | — | `EN-US.Mia.Angry`, `EN-US.Jason.Angry`, `EN-US.Aria.Angry`, `EN-US.Leo.Angry`, `EN-US.Sofia.Angry`, `EN-US.Ray.Angry` | `EN-US.Sofia.Fearful`, `EN-US.Ray.Fearful` | `EN-US.Mia.Sad`, `EN-US.Aria.Sad`, `EN-US.Leo.Sad` |
| ES-US | `ES-US.Isabela.Calm`, `ES-US.Diego.Calm` | `ES-US.Isabela.Happy`, `ES-US.Diego.Happy` | `ES-US.Diego.PleasantSurprised` | `ES-US.Isabela.Angry`, `ES-US.Diego.Angry` | — | `ES-US.Isabela.Sad` |
| FR-FR | `FR-FR.Pascal.Calm` | `FR-FR.Pascal.Happy` | — | — | — | `FR-FR.Pascal.Sad` |
| VI-VN | `VI-VN.Long.Calm` | — | — | — | — | `VI-VN.Long.Sad` |
| DE-DE | — | — | — | — | — | — |
| ZH-CN | — | — | — | — | — | — |
| IT-IT | — | — | — | — | — | — |
| HI-IN | — | — | — | — | — | — |
| JA-JP | — | — | — | — | — | — |
| KO-KR | — | — | — | — | — | — |
| AR-XA | — | — | — | — | — | — |
| PT-BR | — | — | — | — | — | — |

## Chatterbox voices: neutral only

The Chatterbox deployment exposes one male voice per locale and no named
emotional variants. Categorize all of these as base/normal voices. Do not infer
`angry`, `fearful`, or other emotions from the speaker name or from the text.

```text
ar-SA  Chatterbox-Multilingual.ar-SA.Male
da-DK  Chatterbox-Multilingual.da-DK.Male
de-DE  Chatterbox-Multilingual.de-DE.Male
el-GR  Chatterbox-Multilingual.el-GR.Male
en-US  Chatterbox-Multilingual.en-US.Male
es-ES  Chatterbox-Multilingual.es-ES.Male
fi-FI  Chatterbox-Multilingual.fi-FI.Male
fr-FR  Chatterbox-Multilingual.fr-FR.Male
he-IL  Chatterbox-Multilingual.he-IL.Male
hi-IN  Chatterbox-Multilingual.hi-IN.Male
it-IT  Chatterbox-Multilingual.it-IT.Male
ja-JP  Chatterbox-Multilingual.ja-JP.Male
ko-KR  Chatterbox-Multilingual.ko-KR.Male
ms-MY  Chatterbox-Multilingual.ms-MY.Male
nl-NL  Chatterbox-Multilingual.nl-NL.Male
nb-NO  Chatterbox-Multilingual.nb-NO.Male
pl-PL  Chatterbox-Multilingual.pl-PL.Male
pt-BR  Chatterbox-Multilingual.pt-BR.Male
ru-RU  Chatterbox-Multilingual.ru-RU.Male
sv-SE  Chatterbox-Multilingual.sv-SE.Male
sw-KE  Chatterbox-Multilingual.sw-KE.Male
tr-TR  Chatterbox-Multilingual.tr-TR.Male
zh-CN  Chatterbox-Multilingual.zh-CN.Male
```

## Resolver requirements

A function implementing this document should:

1. Read one recognized trailing emotion tag and remove it from the spoken text.
2. Select the response locale independently of the emotion.
3. Use normal/base Mia for untagged EN-US output.
4. Prefer the requested speaker when that speaker exposes the emotion.
5. Otherwise choose another exact voice from the same locale and emotion column.
6. Apply the fallback table without crossing locales or inventing voice names.
7. Pass the resulting exact voice ID to `speak --voice` and the cleaned text to
   `--text`.
8. Treat an empty cleaned string as invalid rather than synthesizing silence.

## Subjective EN-US review workflow

Use the interactive reviewer to audition every currently exposed EN-US Magpie
voice plus the EN-US Chatterbox voice:

```sh
go run ./cmd/voice-review
```

The Go reviewer automatically discovers the live catalog and starts at the
first voice that still needs classification. Its colored panels degrade to
plain text when output is not a terminal. It saves after every successful play
and every edit, so it is safe to interrupt and resume.

Controls use mnemonic keys: **R** replays, **S** changes the sentence, **C**
changes categories, **T** changes thoughts, **N** or Enter advances, **P** goes
to the previous voice, **L** lists progress, a voice number jumps directly, and
**Q** quits. Run with `--list` for status without playing audio.

Reviews are stored in `scripts/tts/en_us_voice_reviews.json` by default. Each
voice entry records the exact voice ID and deployment function ID, the sentence
used, user-selected categories, free-form thoughts, play count, and update time.
Use `--data PATH` to keep a separate review session.

After a review session, give an agent both files with this instruction:

```text
Read scripts/tts/en_us_voice_reviews.json and TTS_VOICES.md. Update the EN-US
voice classifications and situation mappings using my categories and thoughts.
Preserve exact live voice IDs, keep locale fallback behavior intact, and treat
my observations as subjective preferences. Do not overwrite the review JSON.
```

The resulting updates belong in this Markdown file; the JSON remains the raw,
revisitable evidence rather than a generated artifact.
