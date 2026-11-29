# Typing wardrobe probe

The pilot uses the existing neutral proportions to study layer structure. The current run covers the neutral body, outfit W and hair d1. The local variants were removed from scope.

## A · Typing base

**VERIFIED.** One edit of the standing guide produced the raised-arm pose and chest-level phone. A second edit supplied the alternating thumbs. The output splits the base into torso skin, suit and line, two arm rasters, a phone raster, and a left and right front grip for each frame. The visible upper phone art came from f1. The phone silhouette and the area under the grips are reconstructed so either set of fingers can reveal them. [Registered guide](base/registered-guide.png) · [Layer manifest](layers.json) · [Neutral f1 capture](shots/typing-none.png)

**VERIFIED.** The 512 × 512 canvas, head anchor (256, 163) and feet pivot (256, 503) match the standing probe. Each of the three decoded base layers has zero changed RGBA pixels in the locked lower body. The lock starts at row 266. Through row 329 it excludes the standing arm on screen right at `x ≥ 298 + 0.235 × (y − 266)`. From row 330 it covers the full width. The neutral playback changes 1,619 pixels between f1 and f2, all inside x231–287 and y195–237. [Standing layer contract](../layers.json) · [Typing layer contract](layers.json) · [Neutral capture](shots/typing-none.png)

**INFERRED cleanup · 15–25 minutes.** Trace the neck and wrist joins, smooth the hip splice, and replace the approximation behind the arms with production underpaint. The base bind points would need new registration on the chosen proportions.

## B · Outfit W

**VERIFIED.** One image edit of the registered typing guide supplied W. The extraction assigns jacket body and legwear to the torso band and uses the base grip and phone masks to discard the edit’s baked hands and phone. Screen-left and screen-right sleeves and cuff seams have dedicated layers. Each sleeve occupies the corresponding base arm slot. A small jacket underpaint fills the exposed region around the baked grip. The wrists align well enough for the swap, with rough edges at the two cuffs and the midriff. The left thumb is raised in the f2 capture. [Registered edit](outfit-w/registered-edit.png) · [Layer manifest](layers.json) · [W f2 capture](shots/typing-w.png)

**VERIFIED.** Both typing frames use the same torso, sleeve, cuff, and phone files. W playback changes 1,620 pixels between f1 and f2, all inside x231–287 and y195–237. Sleeve replacement uses fixed registration and keeps the grip and prop layers visible. The silhouette overlay compares the registered dressed source to the bare guide, with 143 base-only and 4,265 dressed-only pixels at alpha 128 or greater. The dressed-only area includes intended jacket and footwear volume. [Layer manifest](layers.json) · [Silhouette overlay](outfit-w/silhouette-diff.png) · [W capture](shots/typing-w.png)

**INFERRED cleanup · 25–45 minutes.** Trace wrist and midriff boundaries and check the generated sock seams against the locked leg raster. A gesture that moves an elbow or wrist would expose more of the approximated jacket underpaint.

## C · Local variants

**VERIFIED.** The updated scope drops the local outfit and hair. An image edit was already in flight when the scope changed. Its result stayed in the generation cache. The preview offers W, None and d1. [Preview](preview.html)

## D · Preview

**VERIFIED.** The local HTML renders Typing and Stand for W and None. It loads the original head and hair layers directly, holds either typing frame on demand, and toggles the W silhouette difference in both poses. Headless playback alternated frames at 247–252 ms between paints. The two captures include a 512 × 512 composite and a magnified upper-body view. [Preview](preview.html) · [Layer manifest](layers.json) · [W capture](shots/typing-w.png) · [Neutral capture](shots/typing-none.png)

**INFERRED cleanup · 5–10 minutes.** Update the grip crop and joint landmarks when the mannequin dimensions change.

## Cost and engine structure

**VERIFIED.** W took one garment edit for this typing kit column and reused it across both frames with a fixed cuff line. Manual garment extraction, cuff placement and visible-underpaint work were still required. [Registered edit](outfit-w/registered-edit.png) · [Layer manifest](layers.json)

**INFERRED.** Budget one edit plus mask and seam labor per outfit per fixed gesture column. The thumb-only reuse result depends on stable shoulders, elbows, wrists, and prop. Budget another fit or pose-specific art when those move enough to expose new fabric or change the silhouette.

**INFERRED.** Give each arm its own shoulder, elbow and wrist anchors. For articulated motion, give a sleeve upper-arm and forearm pieces that share the base joints, with elbow overlap and a wrist-bound cuff extending under the hand. Retain independent per-arm front and back depth around the torso. The test bands draw torso and garment first (30–43), then arms or sleeves and cuffs (45–50), the phone (52), and fingers over it (53–54), before the head (60–69) and front hair (80–82). Use a prop anchor with a primary grip and a secondary grip constraint, plus separate back and front hand coverage so an item can be sandwiched between them. The pilot supplies the fixed anchors and per-frame front grips. Joint deformation remains to be validated. [Layer manifest](layers.json)

## Image-edit prompts

The built-in image editor produced all three selected images.

- **Base f1.** Edit the standing full-body sprite into a chest-level two-handed phone pose. Raise the bare forearms with the elbows at the sides, keep the neutral tank and shorts, and preserve the shoulders, head, waist, legs, feet, framing, flat colors, and transparent background. Use the second image for the grip pose alone. Keep the phone plain and make the thumbs and wrist edges readable.
- **Base f2.** Lift the screen-left thumb diagonally toward the top of the phone and relax the screen-right thumb a few pixels. Keep the palms, wrists, arms, phone, palette, and full-body framing fixed.
- **Outfit W.** Fit the cream cropped hooded jacket, dark pocketed shorts with yellow trim, striped socks, and sneakers to the registered typing guide. Follow the shoulders and elbows, bring each sleeve to a dark cuff with a yellow stripe, and preserve the bare hands over the phone. Keep the original head, pose, framing, midriff, exposed legs, and transparent background.

## Files written

- [base/body-typing-base-arm-l.webp](base/body-typing-base-arm-l.webp)
- [base/body-typing-base-arm-r.webp](base/body-typing-base-arm-r.webp)
- [base/body-typing-base-f1-grip-l.webp](base/body-typing-base-f1-grip-l.webp)
- [base/body-typing-base-f1-grip-r.webp](base/body-typing-base-f1-grip-r.webp)
- [base/body-typing-base-f2-grip-l.webp](base/body-typing-base-f2-grip-l.webp)
- [base/body-typing-base-f2-grip-r.webp](base/body-typing-base-f2-grip-r.webp)
- [base/body-typing-base-line.webp](base/body-typing-base-line.webp)
- [base/body-typing-base-phone.webp](base/body-typing-base-phone.webp)
- [base/body-typing-base-skin-fill.webp](base/body-typing-base-skin-fill.webp)
- [base/body-typing-base-suit-fill.webp](base/body-typing-base-suit-fill.webp)
- [base/registered-guide.png](base/registered-guide.png)
- [layers.json](layers.json)
- [notes.md](notes.md)
- [outfit-w/body-typing-outfit-w-base-reveal.webp](outfit-w/body-typing-outfit-w-base-reveal.webp)
- [outfit-w/body-typing-outfit-w-cuff-l.webp](outfit-w/body-typing-outfit-w-cuff-l.webp)
- [outfit-w/body-typing-outfit-w-cuff-r.webp](outfit-w/body-typing-outfit-w-cuff-r.webp)
- [outfit-w/body-typing-outfit-w-sleeve-l.webp](outfit-w/body-typing-outfit-w-sleeve-l.webp)
- [outfit-w/body-typing-outfit-w-sleeve-r.webp](outfit-w/body-typing-outfit-w-sleeve-r.webp)
- [outfit-w/body-typing-outfit-w-torso-accent-fill.webp](outfit-w/body-typing-outfit-w-torso-accent-fill.webp)
- [outfit-w/body-typing-outfit-w-torso-detail.webp](outfit-w/body-typing-outfit-w-torso-detail.webp)
- [outfit-w/body-typing-outfit-w-torso-line.webp](outfit-w/body-typing-outfit-w-torso-line.webp)
- [outfit-w/body-typing-outfit-w-torso-primary-fill.webp](outfit-w/body-typing-outfit-w-torso-primary-fill.webp)
- [outfit-w/registered-edit.png](outfit-w/registered-edit.png)
- [outfit-w/silhouette-diff.png](outfit-w/silhouette-diff.png)
- [preview.html](preview.html)
- [shots/typing-none.png](shots/typing-none.png)
- [shots/typing-w.png](shots/typing-w.png)
