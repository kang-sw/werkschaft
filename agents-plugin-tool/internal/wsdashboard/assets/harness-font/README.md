# Harness badge font: Nunito ExtraBold (subset)

- Source: https://github.com/googlefonts/nunito, `fonts/variable/Nunito[wght].ttf`
  (sha256 `bb55a5ca5c2042335b3991af27c4d0705d0ef41cac6164ac737fd8f2a1e85207`).
  License: SIL Open Font License 1.1 (`OFL.txt` beside this file, copied from
  that repository).
- `Nunito-ExtraBold-subset.woff2` is that font instanced at wght 800 and
  subset to exactly `A-Z a-z 0-9 ? π`: 64 mapped code points, 65 glyphs
  including `.notdef`, 4,808 bytes. Layout features are disabled.
- Served under a name that carries a hash of the bytes (`harness_font.go`) and
  declared by the page's inline `@font-face` (family `WsHarnessBadge`).

Regenerate in a fresh temporary directory outside the repository. Verify the
source hash before instancing; do not substitute a different source font.
This subset was generated with fontTools 4.69.1 and brotli 1.2.1.

```sh
font_tmp=$(mktemp -d)
cd "$font_tmp"
curl -fL --globoff \
  'https://raw.githubusercontent.com/googlefonts/nunito/main/fonts/variable/Nunito[wght].ttf' \
  -o Nunito.ttf
printf '%s  %s\n' \
  bb55a5ca5c2042335b3991af27c4d0705d0ef41cac6164ac737fd8f2a1e85207 \
  Nunito.ttf | shasum -a 256 -c -
# Continue only after the hash check succeeds.
python3 -m venv venv
venv/bin/python -I -m pip install fonttools==4.69.1 brotli==1.2.1
venv/bin/python -I -m fontTools.varLib.instancer Nunito.ttf wght=800 \
  --output=Nunito-800.ttf
venv/bin/python -I -m fontTools.subset Nunito-800.ttf \
  --unicodes=U+0041-005A,U+0061-007A,U+0030-0039,U+003F,U+03C0 \
  --layout-features='' --flavor=woff2 \
  --output-file=Nunito-ExtraBold-subset.woff2
venv/bin/python -I -c '
from fontTools.ttLib import TTFont
f = TTFont("Nunito-ExtraBold-subset.woff2")
expected = set(map(ord, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789?π"))
assert set(f.getBestCmap()) == expected
assert len(f.getGlyphOrder()) == 65
'
wc -c Nunito-ExtraBold-subset.woff2
```

Copy the verified output beside this README. Run
`node --test internal/wsdashboard/harness-font.test.js` from the tooling
module to check the embedded font using only Node's built-in modules.
