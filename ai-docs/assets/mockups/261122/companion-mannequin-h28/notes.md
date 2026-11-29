# h28 standing mannequin

## A · Base body

**VERIFIED.** The first built-in image edit yielded a smooth white mannequin with a bent arm on the hip, a lowered arm, and staggered feet. Three transparent 512 × 512 layers separate dark ink, soft neutral form shading, and a pure RGB 255/255/255 tint fill. Registration places the lowest sole at row 503 and tucks the neck beneath the head at (255, 184). The head, eye, mouth, and hair assets resolve to the existing pack. [White guide](base/registered-guide.png) · [Layer manifest](layers.json)

**INFERRED cleanup · 5–15 minutes.** The original shoes hide the exact bare-foot contours. If a tighter fit is needed for future footwear, check the toe widths and angles against the same rig.

## B · Tint and neck join

**VERIFIED.** The head and body share one tint in the preview. The h28 swatch `#fed4b9` was sampled from the flat skin areas of the source art. The two additional skin tones are `#d39871` and `#87513c`. At the joint the head and neck masks overlap through row 184, and the join shows continuous coverage at all four preview tints. [Reference](shots/h28-off.png) · [Warm](shots/warm-off.png) · [Deep](shots/deep-off.png) · [White](shots/white-off.png)

**INFERRED cleanup · 0 minutes.** The neck join is ready for this stand pose.

## C · Outfit W

**VERIFIED.** One built-in image edit dressed the lavender `#c5a9d9` guide. The registered edit contains the cream cropped jacket, dark top and shorts, striped socks, and shoes. Alpha, lavender color thresholds, and the base silhouette guided the extraction. Four layers carry garment ink, raster detail, tintable cream, and tintable amber. [Tinted edit input](base/tinted-edit-input.png) · [Registered edit](outfit-w/registered-edit.png) · [Layer manifest](layers.json)

**VERIFIED.** Outfit W required zero skin painting and uses zero outfit-specific skin layers or reveal masks. Across four tints, sample pixels on the neck, midriff, both hands, and both thighs matched exactly with the outfit on and off. The silhouette overlay shows 405 base-only pixels and 4,807 dressed-edit-only pixels from row 190 downward. Most of the added area is jacket and shoe volume. The edit shifts the contours slightly around the cuffs, thighs, and sock tops. [Reference with outfit](shots/h28-on.png) · [Reference without outfit](shots/h28-off.png) · [Silhouette difference](shots/h28-on-diff.png)

**INFERRED cleanup · 10–20 minutes.** Refine the garment mask where the cuffs and sock tops meet the base if production needs a tighter edge. The same pure-white fill should carry exposed skin for additional outfits on this pose. Each new garment still needs its own edge alignment and mask.

## D · Preview

**VERIFIED.** The local HTML opens directly from disk. The 12 headless-browser captures cover four tints with the outfit off, on, and on with the silhouette difference. Cyan marks base-only pixels. Orange marks dressed-edit-only pixels. The overlay compares the registered edit against the mannequin below the head. [Preview](preview.html) · [Manifest](layers.json) · [Example capture](shots/deep-on-diff.png)

**INFERRED cleanup · 0 minutes.** The current preview covers the requested controls and states.

## Edit prompt summaries

**A · Base**

> Replace the outfit below the existing chin with a jointless matte white display mannequin. Use continuous featureless forms, rounded mitten hands, flattened feet, cool gray form shading, and dark contour ink. Match the bent hand on the hip, lowered hand, hip and knee positions, staggered feet, and whole-body placement of the 2.9-head reference. Keep the existing head as a registration landmark and use a transparent background.

**C · Outfit W**

> Dress the lavender mannequin in the supplied ivory off-shoulder jacket, dark cropped top and shorts, striped socks, and ivory and amber shoes. Preserve the lavender exposure at the lower neck, midriff, thighs, and hand. Match the mannequin's head, scale, pose, and placement and retain dark ink with a transparent background.
