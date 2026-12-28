# KO v3 Stage 2

The scripts use only the locked local deck and the Stage 1 sidecars. Run the commands from this scratch directory except where stated. All video files are captured locally under the stage2 subdirectory. Keep the working directory of the ws process at its default checkout and cd to scratch inside the command.

The two browser runs use the default Playwright headless shell on Darwin with NODE_PATH=$HOME/.npm/_npx/<playwright-install>/node_modules and PLAYWRIGHT_BROWSERS_PATH=$HOME/Library/Caches/ms-playwright. Use local exec.locked for browser and video jobs. No credentials or network are required.

1. python3 -IB video.py validates the locked paths, verifies all 21 JS blocks and prepares the 27-frame preflight. node --check capture.mjs verifies the offline capture script. The initial script preparation passed.
2. (cd stage2 && node ../capture.mjs --preflight) && python3 -IB validate_frames.py
3. Inspect every PNG in stage2/pre and the CDP fonts and geometry in stage2/qa/preflight.json. A small CSS repair, if required, must preserve manifest and timing parity, be mirrored in the deck preview and documented in stage2/qa/css-fix.json with original and changed document hashes. Repeat steps 1 and 2 after any edit. If a redesign is needed, stop and escalate.
4. Only after visual approval, python3 -IB validate_frames.py --listened-and-viewed records the preflight digest.
5. (cd stage2 && node ../capture.mjs --encode >qa/capture.log 2>&1) launches two capture workers with two encoder threads per chapter, 1920 × 1080 at 30 fps, CRF 18 medium. Review the log summary and exit status. No video frame dump is retained.
6. python3 -IB mux.py && python3 -IB pictures.py && python3 -IB reveal.py && python3 -IB spectral.py && python3 -IB verify.py. Check output for every assertion. The mp4 and stills are still in the scratch folder.
7. Inspect the five overview sheets, all stills and 11 three-panel word strips in stage2/pics, and the duplicate poster content. Each strip shows the previous frame, the word onset and three frames later. Use the actual visual findings and the sha256 of stage2/qa/preflight.json and stage2/qa/pictures.json for stage2/qa/visual-review.json, keys layout, motion, preflight, pictures.
8. python3 -IB report.py && python3 -IB delivery.py --install writes the final sync manifest, production check, movie, posters and SHA256SUMS.txt to the existing video output. Check both leak scans, 35 independent checksum lines and the independent SHA256SUMS digest. Preserve stage2/qa/delivery.json.
9. python3 -IB delivery.py --cleanup removes only generated scratch videos and PNGs after verifying all installed files. Retain the compact QA evidence, scripts and Stage 1 audio masters.

Send STAGE2_COMPLETE to the lead so grant g2 can be revoked. No Git operations or changes to other packages.
