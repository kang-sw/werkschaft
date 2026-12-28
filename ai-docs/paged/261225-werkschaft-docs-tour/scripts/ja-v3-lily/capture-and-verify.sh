#!/bin/bash
set -euo pipefail
test "${GO_STAGE2_CH0708:-}" = 1
cd "$(dirname "$0")"
node capture.mjs GO_STAGE2_CH0708 2>&1 | tee capture.log
for part in mux colors pictures decoded spectral verify; do
    python3 -B -u "$part.py" GO_STAGE2_CH0708 2>&1 | tee "$part.log"
done
