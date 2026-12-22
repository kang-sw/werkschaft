"""Assemble the default lead workflow manual the way the Go loader does.

Only the includes listed in the default manual's own frontmatter are
followed, in order, so parts that a future mode renderer keeps out of the
default include list stay excluded here as well. Variable placeholders are
left intact (the loader's nil-vars form).
"""

from pathlib import Path


def _strip_frontmatter(text):
    lines = text.replace("\r\n", "\n").split("\n")
    if not lines or not lines[0].startswith("---"):
        return None, text
    for index in range(1, len(lines)):
        if lines[index].strip() == "---":
            return lines[1:index], "\n".join(lines[index + 1:])
    return None, text


def _include_names(frontmatter_lines):
    names = []
    in_includes = False
    for line in frontmatter_lines or []:
        if line.startswith("includes:"):
            in_includes = True
            continue
        if in_includes:
            stripped = line.strip()
            if stripped.startswith("- "):
                names.append(stripped[2:].strip())
            elif line and not line[0].isspace():
                in_includes = False
    return names


def assemble_lead_workflow_manual(rsrc_dir):
    """Return the default (no harness, no profile) assembled manual body."""
    rsrc_dir = Path(rsrc_dir)
    manual_dir = rsrc_dir / "lead-workflow-manual"
    frontmatter, body = _strip_frontmatter(
        (manual_dir / "lead-workflow-manual.md").read_text(encoding="utf-8"))
    parts = []
    for name in _include_names(frontmatter):
        local = manual_dir / f"{name}.md"
        path = local if local.is_file() else rsrc_dir / f"{name}.md"
        _, part_body = _strip_frontmatter(path.read_text(encoding="utf-8"))
        parts.append(part_body.strip())
    full = body.strip()
    include_text = "\n\n".join(parts)
    if include_text:
        if full:
            full += "\n\n"
        full += include_text
    return full
