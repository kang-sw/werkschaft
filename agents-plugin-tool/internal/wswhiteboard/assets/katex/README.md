# Vendored KaTeX

- Package: `katex` 0.19.1 from npm, file `dist/katex.min.js` (the single-file
  UMD/IIFE build that sets `window.katex`).
- License: MIT, see `LICENSE` beside this file (copied from the package).
- Why this build: renders exclusively with `output: "mathml"`, `trust: false`,
  and zero `.woff2` fonts or KaTeX HTML-font CSS, so equations render natively
  offline and inside opaque-origin `srcdoc` frames without external network
  requests or font asset bloat.
- Update: `npm pack katex@<x.y.z>`, copy `package/dist/katex.min.js` and
  `package/LICENSE` here, and bump the version above. The shared file name the
  pages load carries a hash of the embedded bytes (`wb-katex-<12hex>.js`), so a
  new version is served under a fresh immutable name instead of colliding with
  a cached copy.
