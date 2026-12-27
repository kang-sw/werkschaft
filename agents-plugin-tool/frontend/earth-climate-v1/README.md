# Earth Climate Table (`earth-climate-v1`) — Decoded CSV

This directory contains [`climate.csv`](./climate.csv), a readable CSV edition of the decoded 1991–2020 global climate and elevation table embedded in the program (served in-program as `/s/earth-climate-v1.bin` with notice `/s/earth-climate-v1.txt`).

- **CSV path:** `agents-plugin-tool/frontend/earth-climate-v1/climate.csv` (must not move because shipped versions link to it)
- **README path:** `agents-plugin-tool/frontend/earth-climate-v1/README.md` (must not move because shipped versions link to it)
- **Full notice:** [`../../internal/wsdashboard/NOTICE-earth-climate-v1.txt`](../../internal/wsdashboard/NOTICE-earth-climate-v1.txt)

## File Summary

- **Rows:** 67,420 land cells (67,421 lines including header, LF line endings)
- **Size:** 8,848,815 bytes
- **SHA-256:** `4d08151eef73c71b41912ce96110af8a04b181899e0f4859038d1848d267b225`
- **Period:** 1991–2020 monthly normals (averaged across 1991–2000, 2001–2010, and 2011–2020)
- **Grid:** Global 0.5° × 0.5° longitude–latitude grid (720 × 360 cells). Rows are land cells in ascending grid order (`row * 720 + column`), eastward from 180° W and northward from 90° S. Land cell centres span `-55.75` to `83.75`° latitude and `-179.75` to `179.75`° longitude.
- **Format:** Decoded directly from the embedded WECT v1 table (`earth-climate-v1.bin.gz`, 536,800 bytes gzip, SHA-256 `d48bdd146a617950fcef1d29a96d0fdc0ebd53d80627a24a05db43db2acf0327`).

## Columns, Units, and Precision

| Column(s) | Unit | Count | Values, Precision, and Range |
| --- | --- | --- | --- |
| `lat_deg` | degrees north | 1 | Cell-centre latitude on the 0.5° grid (ending in `.25` or `.75`), `-55.75` to `83.75`. |
| `lon_deg` | degrees east | 1 | Cell-centre longitude on the 0.5° grid (ending in `.25` or `.75`), `-179.75` to `179.75`. |
| `elevation_m` | metres (m) | 1 | Exact decoder value from WECT v1: `-400 + 25 * byte` (25 m step, max rounding error 12.5 m). Observed range: `-75` to `5725` m. |
| `elevation_filled` | flag (`0` or `1`) | 1 | Elevation source flag (see below). |
| `jan_temp_C` … `dec_temp_C` | degrees Celsius (°C) | 12 | Monthly mean air temperature at `elevation_m`. Exact decoder value: `-65 + 0.5 * byte` (0.5 °C step, max rounding error 0.25 °C). Observed range: `-48` to `39` °C. |
| `jan_precip_mm` … `dec_precip_mm` | millimetres (mm) | 12 | Monthly precipitation total. Decoded as `(byte / 5)^2` (exact multiples of 0.04 mm, formatted rounded to 0.01 mm with no trailing zeros). Quantization error is at most `0.01 + 0.2 * sqrt(total)` mm. Observed range: `0` to `1866.24` mm. |

Values in `climate.csv` reflect the quantized bytes stored in `earth-climate-v1.bin.gz`, not unquantized upstream decimals.

## Data Sources and `elevation_filled` Provenance

Because CRU TS v4.09 supplies climate variables without cell elevations, this table combines three upstream sources:

- **Temperatures and precipitation (all 67,420 cells):** CRU TS v4.09 (`tmp` and `pre`, 1991–2020 decade archives `cruts.2503051245.v4.09`).
- **`elevation_filled = 0` (66,462 cells):** [CRU CL 2.0](https://crudata.uea.ac.uk/cru/data/hrg/tmc/) ten-minute elevation grid (`grid_10min_elv.dat.gz`). Each cell's reference elevation is the equal average of the 1–9 available ten-minute elevations in that cell (retaining zero and negative values, converted from km to whole metres), rounded once to 25 m in the codec.
- **`elevation_filled = 1` (958 cells):** Land cells with no value in the CRU CL 2.0 elevation grid (verified against the pinned 958-cell gap-set SHA-256 `f6a6359a0d69b9224c13783b4a1f3351a118b8675cdbc7b8ebf8bce6b19b25eb`). Filled with the plain mean of all 900 60″ [NOAA ETOPO 2022](https://doi.org/10.25921/fd45-gt74) ice surface samples in the cell, counting every negative sample as zero, rounded once to 25 m in the codec.

## Licence Reading and Upstream Notices

Upstream CRU TS v4.09 pages disagree with the CRU general overview page:

- The [CRU TS v4.09 page](https://crudata.uea.ac.uk/cru/data/hrg/cru_ts_4.09/) and [CEDA CRU TS v4.09 record](https://catalogue.ceda.ac.uk/uuid/9cf07e92afaa405da4f40b6733f362d3/) both specify the [Open Government Licence v3.0 (OGL v3.0)](https://www.nationalarchives.gov.uk/doc/open-government-licence/version/3/).
- The [CRU High-Resolution Gridded Datasets general overview page](https://crudata.uea.ac.uk/cru/data/hrg/) specifies the [Open Database License (ODbL) 1.0](https://opendatacommons.org/licenses/odbl/1-0/) and [Database Contents License (DbCL) 1.0](https://opendatacommons.org/licenses/dbcl/1-0/) under Attribution and Share-Alike. That overview page also lists CRU CL 2.0, while neither the [ten-minute climatology listing](https://crudata.uea.ac.uk/cru/data/hrg/tmc/) nor its [`readme.txt`](https://crudata.uea.ac.uk/cru/data/hrg/tmc/readme.txt) states a separate licence; do not assume CRU TS v4.09's OGL v3.0 covers CRU CL 2.0.

Because the CRU TS v4.09 page and CEDA record (OGL v3.0) disagree with the CRU overview page (ODbL 1.0 + DbCL 1.0), this project explicitly applies the stricter reading:

- **Database:** [Open Database License (ODbL) 1.0](https://opendatacommons.org/licenses/odbl/1-0/)
- **Database contents:** [Database Contents License (DbCL) 1.0](https://opendatacommons.org/licenses/dbcl/1-0/)

This is our reading, not legal advice or assurance. Upstream credits, rights notices, and terms—including OGL v3.0 and CC0 1.0—remain in force and are preserved in full in [`NOTICE-earth-climate-v1.txt`](../../internal/wsdashboard/NOTICE-earth-climate-v1.txt).

### Required Credits

- **CRU TS v4.09:**
  - `Climatic Research Unit (University of East Anglia) and Met Office` (OGL v3.0 — [CRU TS v4.09 page](https://crudata.uea.ac.uk/cru/data/hrg/cru_ts_4.09/), [CEDA record](https://catalogue.ceda.ac.uk/uuid/9cf07e92afaa405da4f40b6733f362d3/))
  - `Climatic Research Unit, University of East Anglia` (ODbL 1.0 / DbCL 1.0 — [CRU overview page](https://crudata.uea.ac.uk/cru/data/hrg/))
  - Harris I, Osborn TJ, Jones P and Lister D (2020) Version 4 of the CRU TS Monthly High-Resolution Gridded Multivariate Climate Dataset. *Sci Data* 7, 109. https://doi.org/10.1038/s41597-020-0453-3
- **CRU CL 2.0:**
  - `CRU / University of Oxford / International Water Management Institute (CRU/Oxford/IWMI)` ([listing](https://crudata.uea.ac.uk/cru/data/hrg/tmc/), [`readme.txt`](https://crudata.uea.ac.uk/cru/data/hrg/tmc/readme.txt))
  - New M, Lister D, Hulme M and Makin I (2002) A high-resolution data set of surface climate over global land areas. *Climate Research* 21, 1–25. https://doi.org/10.3354/cr021001
- **NOAA ETOPO 2022:**
  - NOAA National Centers for Environmental Information (2022). ETOPO 2022 15 Arc-Second Global Relief Model (60″ ice surface variant). https://doi.org/10.25921/fd45-gt74
  - Dedicated under CC0 1.0 (public domain) without warranty of any kind; see the [NOAA NCEI metadata record](https://www.ncei.noaa.gov/metadata/geoportal/rest/metadata/item/gov.noaa.ngdc.mgg.dem%3Aetopo_2022/html).

Use of these datasets does not imply endorsement by the Climatic Research Unit, the University of East Anglia, the Met Office, the University of Oxford, the International Water Management Institute, NOAA, or NCEI.
