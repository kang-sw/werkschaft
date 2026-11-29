# Stand wardrobe probe

## A · Base

**Verified.** One edit of the standing master produced the neutral tank-and-shorts body. The registered guide retains the source head as an edit landmark. The three body assets cover the neck down on a 512 × 512 canvas. The rig records a head anchor of (256, 163) and a feet pivot of (256, 503). The guide’s lowest opaque sole moved from row 492 to 503 with a single vertical scale below the chin. The original head, eyes, mouth, and d1 hair are referenced directly by the preview. [Registered guide](base/registered-guide.png) · [Layer manifest](layers.json)

**Inferred cleanup · 15–30 minutes.** Trace the final neck join and check both foot shapes against the production silhouette. The flat skin tone under the unitard is a proxy for cropped clothing.

## B · Outfit W

**Verified.** One edit dressed the registered guide. Landmark registration and a cut biased toward the base skin mask retained the jacket, shorts, striped socks, and shoes. A small midriff reveal mask hides the unitard over the skin proxy. The hanging hand needed a hand-placed cutoff at the cuff. A thin second edge remains near the thighs. All visible garment pieces were assigned to the front stack. [Registered edit](outfit-w/registered-edit.png) · [Silhouette difference](outfit-w/silhouette-diff.png) · [Layer manifest](layers.json)

**Inferred cleanup · 20–40 minutes.** Trace sleeve openings and exposed-leg seams against the base. Replace the flat midriff proxy if the final outfit needs exposed anatomy detail.

## C · Outfit and hair L

The full local preview resolves the L layers through relative paths. [Local preview](../companion-local-cast-v2/wardrobe-probe/preview.html)

## D · Preview

**Verified.** The manifest records each compositor input, mode, and z-order. The full local HTML offers three outfits and two hair sets. The shared HTML offers W, None, d1, and a link to the full local HTML. Both pages use relative image paths and can be opened directly. Cyan shows pixels present only in the base silhouette. Orange shows pixels present only in the registered dressed edit. The orange area includes intended garment volume. All six combinations and both overlays were inspected as in-memory composites generated from the manifest. The HTML controls were reviewed in source. [Shared preview](preview.html) · [Layer manifest](layers.json)

**Inferred cleanup · 0–10 minutes.** The static preview needs no additional art preparation. Each new outfit needs its own registered silhouette overlay.

**Inferred scale decision.** Keep hair as a reusable head-bound layer set. Try a single typing pilot with explicit shoulder, elbow, wrist, and torso occlusion masks. Use a body registered for each pose and draw sleeve variants for each gesture. Extend to perched and dangle after the pilot establishes a repeatable seam and occlusion budget.
