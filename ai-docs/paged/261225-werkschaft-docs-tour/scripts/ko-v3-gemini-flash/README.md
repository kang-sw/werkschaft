# Korean v3 Stage 1

All commands run under python3 -IB from this directory. The pre-TTS deck remains the only narration input. The English v3 SRT supplies line breaks and wording only. All temporary audio and evidence stay here. No browser, video encoder or Git command is used.

## Beat 1

- Run `python3 -IB synth.py` for a fresh pinned offline plan and `python3 -IB test_offline.py` for four offline checks. Tests block credential opens and socket activity and use a two-second synthetic audio fixture.
- The estimates in plan.json use 4.77 Hangul syllables per second, one input token per character including the 44-character instruction, and 25 output tokens per second rounded up per request. Korean v2 used USD 0.50 / 9 per million input / audio output tokens. The estimates exclude retakes and are approximate.
- Stop at READY_FOR_ENV.

## Beat 2

Wait for the lead's read grant and GO_API. Only after both arrive, record the authorized document SHA-256 as the sole line in GO_API in this directory.

1. Run `python3 -IB synth.py --go-api ch01` alone. One take is reserved per paid attempt, including failures. Zero automatic retries. Never print credentials or response errors.
2. Run `python3 -IB qa.py listen ch01 1` and feed the returned base64 WAV clip paths in sequence to local audio(). Each contains untouched sample-aligned mono PCM. Compare every phrase to plan.json including the four successive token beats. Check native Korean, pacing, clicks, repeats, clipping, missing endings and prompt leakage. Use --start and --end in seconds for targeted replay.
3. Use `python3 -IB qa.py pass ch01 1 --notes "…"` only after actual listening. Use reject for a flawed take. An individual retake needs --retake with a reason and the same chapter identifier. Keep every reservation. Stop before 15 total attempts.
4. After ch01 passes, run `python3 -IB synth.py --go-api ch02 ch03 ch04 ch05 ch06 ch07 ch08`. Repeat listening and recording for each take, especially brand names, tiers, numbers and the final dictation.
5. After all eight are approved run `python3 -IB qa.py finish`. This closes API access in the scripts. Report API_DONE immediately for revocation. Wait for GO_LOCK.

## Beat 3

Only after revocation and GO_LOCK, record the SHA-256 of api-done.json as the sole line in GO_LOCK. No Beat 3 module imports the request runner.

1. Run `python3 -IB align.py --clips`. Review the waveform candidates in work/align and listen to cue and edge excerpts under listen/chNN. Use `python3 -IB align.py ch08 --detail FIRST_MS LAST_MS` for 5 ms evidence. The columns give source ms, RMS, peak magnitude, zero crossings and difference RMS.
2. Enter each chapter in overrides.json with sourceSha256, boundaries and notes. Each sNN.J key names the incoming phrase and maps to [precedingEndMs, onsetMs] in original chapter milliseconds. Use head and tail for outer speech edges. Step 72 requires 11 individually measured pairs from s72.1 through s72.11. Confirm the revised excerpts by listening before recording checkedAudioAndWaveformSha256 from the current alignmentSha256. Pure duration estimates cannot be accepted.
3. Run `python3 -IB timing.py` for the master frame schedule at 30 fps. Audio tempo and Step 72 motion stay at 1.0. Other short beats use EN v3 visual-only motion rates. Only the pause after Step 72 can grow to allow 400 ms beyond reply settlement. Inspect edits and joins by ear. A cutsMs override maps the prior step number to a verified quiet point in the existing gap. The solver rejects unsafe cuts and checks that removing inserted samples restores the entire decoded PCM.
4. Run `python3 -IB lock.py` to stage the four files in scratch and syntax-check the JavaScript. Run `python3 -IB master.py` for chapter and full PCM24 WAV and AAC-LC 192 kb/s at 48 kHz stereo. Run `python3 -IB publish.py` for independent clock, caption, master and join validation. Run `python3 -IB joins.py` for WAV and AAC excerpts, listen to edited joins and verify the master before saving the sync-manifest.json digest in checked-master.
5. Run `python3 -IB publish.py --install` only after verification. It backs up and verifies all four originals before mutation, checks the installed files and writes audio, captions and the draft manifest to the new Stage 1 target only. Report STAGE1_COMPLETE using stage1-hashes.json and the verified manifest.
