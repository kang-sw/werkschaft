"""Makes the result that the reference method of the land light (t9ab) gives for the small made-up terrain.

    python3 agents-plugin-tool/frontend/land-light-trial/fixture-t9ab.py <main.rs> <output.json>

To remake the committed file, from the repository root on Linux (the reference is native Rust):

    mkdir -p <new folder>
    git archive 8fd106cd24:agents-plugin-tool/frontend/scratch-terrain sim | tar -x -C <new folder>
    python3 agents-plugin-tool/frontend/land-light-trial/fixture-t9ab.py <new folder>/sim/main.rs \\
        agents-plugin-tool/frontend/src/scenery/earth/fixtures/land-light-t9ab.json

Needs rustc (or $RUSTC) and git, no crates.

The terrain, the sun, the grid sizes and the run are those of fixture.py, and the terrain has to be the one in
land-light.json. The only difference is t9ab.patch, applied to the temporary copy of main.rs. In light_step() it:
  - shades every light cell, those only the bounce looks at just at even x and even y with the mean in between, and lets
    the bounce read the level whose height was hit
  - walks sky and bounce at even x and even y only, in 8 directions that alternate between neighbours
  - fills the other used cells from those where the ground fits, and walks the rest one by one
  - drops the timing of the parts

The output is {main, patch, terrain, levels}: the SHA-256 of main.rs, t9ab.patch and land-light.json, then the levels in
the reference's order 0..3, each {expected} as in land-light.json.
"""
import base64
import hashlib
import json
import pathlib
import subprocess
import sys
import tempfile

sys.dont_write_bytecode = True
HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import fixture  # noqa: E402

PATCH = HERE / 't9ab.patch'
TERRAIN = HERE.parent / 'src/scenery/earth/fixtures/land-light.json'


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def terrain():
    """The terrain of fixture.py, which must still be the committed one."""
    levels, kept = fixture.terrain(), json.loads(TERRAIN.read_text())
    if (tuple(kept['sun']), kept['yaw'], kept['snowy']) != (fixture.SUN, fixture.YAW, fixture.SNOWY):
        fixture.stop(f'{TERRAIN.name} has another sun, yaw or snow line than fixture.py')
    for l, (level, old) in enumerate(zip(levels, kept['levels'], strict=True)):
        for name, value in level.items():
            if old[name] != (base64.b64encode(value).decode() if isinstance(value, bytes) else value):
                fixture.stop(f'level {l}: {name} of {TERRAIN.name} is not what fixture.py makes')
    return levels


def patched(source, work):
    """main.rs with the grid sizes of fixture.py and t9ab.patch."""
    old = fixture.patched(source)
    copy = work / 'main.rs'
    copy.write_text(old)
    if subprocess.run(['git', 'apply', PATCH], cwd=work).returncode:
        fixture.stop(f'{PATCH.name} does not apply')
    new = copy.read_text()
    if new == old:  # git leaves the file alone without an error if the folder is inside a repository
        fixture.stop(f'{PATCH.name} changed nothing')
    return new


def main():
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    source, out = (pathlib.Path(a).resolve() for a in sys.argv[1:])
    levels = terrain()
    with tempfile.TemporaryDirectory(prefix='land-light-t9ab-') as tmp:
        work = pathlib.Path(tmp)
        fixture.check(levels, fixture.reference(patched(source, work), levels, work))
    made = {'main': fixture.MAIN_SHA256, 'patch': sha(PATCH), 'terrain': sha(TERRAIN),
            'levels': [{'expected': base64.b64encode(level['expected']).decode()} for level in levels]}
    text = json.dumps(made, separators=(',', ':')) + '\n'
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(text)
    for l, level in enumerate(levels):
        print(f'{hashlib.sha256(level["expected"]).hexdigest()}  hl{l}  {len(level["expected"])} bytes')
    print(f'{sha(out)}  {out.name}  {len(text)} bytes')


if __name__ == '__main__':
    main()
