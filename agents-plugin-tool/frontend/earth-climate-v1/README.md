# Earth Climate Table (`earth-climate-v1`)

[`climate.csv`](./climate.csv) is the retained readable decoded edition of the 67,420-cell 1991–2020 climate and elevation table (67,420 land rows plus header, LF line endings, 8,848,815 bytes, SHA-256 `4d08151eef73c71b41912ce96110af8a04b181899e0f4859038d1848d267b225`). Neither `agents-plugin-tool/frontend/earth-climate-v1/climate.csv` nor `agents-plugin-tool/frontend/earth-climate-v1/README.md` may move because shipped versions link to both paths. The binary table and notice file are no longer embedded in the daemon; see the historical [`NOTICE-earth-climate-v1.txt` at commit `2131cd8e959cd26e3ccdbc56bdb688cf732c09b2`](https://github.com/kang-sw/werkschaft/blob/2131cd8e959cd26e3ccdbc56bdb688cf732c09b2/agents-plugin-tool/internal/wsdashboard/NOTICE-earth-climate-v1.txt) (locally: `git show 2131cd8e959cd26e3ccdbc56bdb688cf732c09b2:agents-plugin-tool/internal/wsdashboard/NOTICE-earth-climate-v1.txt`) for archive hashes, binary encoding, and full upstream terms.

## Columns, Units, and Precision

Rows follow ascending grid order on a 0.5° grid (`row * 720 + column`), eastward from 180° W and northward from 90° S.

| Columns | Unit | Precision |
| --- | --- | --- |
| `lat_deg`, `lon_deg` | deg | Cell centres (`.25` or `.75`). |
| `elevation_m` | m | Proxy reference height, `-400 + 25 * byte` (25 m step, max rounding error 12.5 m). |
| `elevation_filled` | `0`/`1` | Elevation source flag below. |
| `jan_temp_C`–`dec_temp_C` | °C | Monthly mean air temperature, `-65 + 0.5 * byte` (0.5 °C step, max rounding error 0.25 °C). |
| `jan_precip_mm`–`dec_precip_mm` | mm | Monthly total, `(byte / 5)^2`, formatted to 0.01 mm without trailing zeros. |

Values come from the quantized bytes of the former WECT v1 table (removed from the daemon; format preserved in the pinned historical notice above).

## Sources

- For each calendar month we averaged CRU TS v4.09 monthly temperatures (`tmp`) and precipitation totals (`pre`) over 1991–2020 for all 67,420 land cells.
- `elevation_filled = 0` (66,462 cells) averages the 1–9 available CRU CL 2.0 ten-minute elevations (km to whole m, keeping zero and negatives), rounded once to 25 m.
- `elevation_filled = 1` (958 cells) fills CRU CL 2.0 gaps with the plain mean of all 900 60″ NOAA ETOPO 2022 ice surface samples (negatives counted as zero), rounded once to 25 m.

## Licence and Credits

Upstream CRU TS v4.09 and CEDA pages state OGL v3.0, while the CRU overview page states ODbL 1.0 and DbCL 1.0 and lists CRU CL 2.0 without a separate licence in its listing or readme. Applying the stricter reading, this database uses [Open Database License (ODbL) 1.0](https://opendatacommons.org/licenses/odbl/1-0/) and its contents use [Database Contents License (DbCL) 1.0](https://opendatacommons.org/licenses/dbcl/1-0/). This is our interpretation. It offers no legal advice or assurance. Upstream credits and terms, including OGL v3.0 and CC0 1.0, appear in the [full historical notice](https://github.com/kang-sw/werkschaft/blob/2131cd8e959cd26e3ccdbc56bdb688cf732c09b2/agents-plugin-tool/internal/wsdashboard/NOTICE-earth-climate-v1.txt) pinned at commit `2131cd8e959cd26e3ccdbc56bdb688cf732c09b2`.

- CRU TS v4.09 credits `Climatic Research Unit (University of East Anglia) and Met Office` (OGL v3.0) and `Climatic Research Unit, University of East Anglia` (ODbL 1.0 and DbCL 1.0), [Harris et al. (2020)](https://doi.org/10.1038/s41597-020-0453-3).
- CRU CL 2.0 credits `CRU / University of Oxford / International Water Management Institute (CRU/Oxford/IWMI)`, [New et al. (2002)](https://doi.org/10.3354/cr021001).
- NOAA ETOPO 2022 credits NOAA National Centers for Environmental Information (2022), 60″ ice surface, CC0 1.0 without warranty, [DOI](https://doi.org/10.25921/fd45-gt74).

Use of these datasets implies no endorsement by any provider.
