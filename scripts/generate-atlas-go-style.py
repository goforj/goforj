"""Refresh Atlas's offline copy of Google's Go Style documents from a pinned revision."""

import hashlib
from pathlib import Path
import re
import subprocess


REVISION = "9a3286a5333c7d3b215e02f56e83ba7b977a5e0c"
CHECKSUMS = {
    "guide": "206bd4875cf8a72314ee7e608c8115cb10899bbc16c1853c1f5cb5621d91d4ba",
    "decisions": "6980020e74785bd3cc41c225b95cc516c1aea1b298232d2338f4fc7e3e2f2969",
    "best-practices": "01d0624a2f5b2ca53c62ad6bfd6398e3bf52d62c343447a945aa81b3d84c1b4e",
}
DESTINATION = Path(__file__).resolve().parents[1] / "internal/atlas/guidelines/go-style"


def offline_page(name, checksum):
    """Keep the text, code and anchors while replacing site-only markup."""
    path = f"{REVISION}/go/{name}.md"
    data = subprocess.check_output(
        ["curl", "-fsSL", f"https://raw.githubusercontent.com/google/styleguide/{path}"]
    )
    if hashlib.sha256(data).hexdigest() != checksum:
        raise ValueError(f"Unexpected source checksum for {path}")
    text = data.decode()
    text = re.sub(r"(?m)^\{% (?:end)?raw %\}\n", "", text)
    text = re.sub(
        r"(?m)(\]\(|\]: +)(index|guide|decisions|best-practices)(?=#|\)|$)",
        r"\1\2.md",
        text,
    )
    text = text.replace("[Overview](index.md) | ", "")
    text = text.replace("index.md", "https://google.github.io/styleguide/go/")
    for label in ("good", "bad"):
        text = text.replace(f"<div class='{label}code'></div>", f"**{label.title()}**")
    text = text.replace(" \u2014 ", ", ")
    credit = (
        f"Adapted from [Google's Go Style](https://github.com/google/styleguide/blob/{path}) "
        "by Google, licensed under [CC BY 3.0](https://creativecommons.org/licenses/by/3.0/). "
        "GoForj adjusted local links, example labels, site markup and punctuation for offline use."
    )
    return f"{credit}\n\n{text.rstrip()}\n"


if __name__ == "__main__":
    pages = {name: offline_page(name, digest) for name, digest in CHECKSUMS.items()}
    DESTINATION.mkdir(parents=True, exist_ok=True)
    for name, content in pages.items():
        (DESTINATION / f"{name}.md").write_text(content, encoding="utf-8")
