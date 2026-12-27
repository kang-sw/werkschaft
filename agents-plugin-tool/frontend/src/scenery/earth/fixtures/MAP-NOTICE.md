# Map data in this folder

`map-*.pbf` and `raw-roads.json` hold a small part of Yeongwol, South Korea,
taken from OpenStreetMap. This data is not under the licence of this
repository. It is made available under the Open Database License (ODbL) 1.0:
<https://opendatacommons.org/licenses/odbl/1-0/>. Any rights in individual
contents of the database are licensed under the Database Contents License:
<https://opendatacommons.org/licenses/dbcl/1-0/>.

Credit: OpenFreeMap, © OpenMapTiles, © OpenStreetMap contributors (ODbL,
<https://www.openstreetmap.org/copyright>)

| Files | Source | Date of the data | Retrieved |
| --- | --- | --- | --- |
| `map-*.pbf` | OpenFreeMap vector tiles, revision `20261220_080001_pt`, whole and unchanged after gzip was removed. The names hold zoom, x and y. | 2026-12-20 | 2026-12-27 |
| `raw-roads.json` | OpenStreetMap through the Overpass API. Roads, railways and river islands around the four zoom 14 tiles, cut to that area, with only the tags that the tests use. | 2026-12-27T04:45:31Z | 2026-12-27 |

The heights have another source and other terms: see `height-credits.json`.
