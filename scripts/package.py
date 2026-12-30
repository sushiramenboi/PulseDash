"""Create a portable project zip with an allowlist of distributable files."""
import os
from pathlib import Path
import sys
from zipfile import ZIP_DEFLATED, ZipFile


def package(output):
    root = Path(__file__).resolve().parents[1]
    output.mkdir(exist_ok=True, parents=True)
    archive = output / "PulseDash-macOS-arm64.zip"
    paths = [root / p for p in ["pulse", "README.md", "Demo.command", "Start.command",
                                 "Makefile", "go.mod", ".gitignore", "install.sh"]]
    for folder, pattern in [("cmd", "*.go"), ("internal", "*.go"), ("docs", "*.md"), ("docs", "*.svg"),
                            ("scripts", "*.py"), ("examples", "*.example.json")]:
        paths.extend(sorted((root / folder).rglob(pattern)))
    paths.extend([root / "internal/dashboard/probe.py", root / "internal/dashboard/probe.ps1"])
    if not os.access(root / "pulse", os.X_OK):
        raise ValueError("Build the Mac executable first")
    with ZipFile(archive, "w", ZIP_DEFLATED, compresslevel=8) as z:
        for path in paths:
            if path.is_symlink() or not path.is_file() or root not in path.resolve().parents:
                raise ValueError("Unexpected source file " + str(path))
            z.write(path, str(Path("PulseDash") / path.relative_to(root)))
    with ZipFile(archive) as z:
        assert z.testzip() is None
        for name in ["pulse", "Demo.command", "Start.command"]:
            assert (z.getinfo("PulseDash/" + name).external_attr >> 16) & 0o111
    print(archive)


if __name__ == "__main__":
    package(Path(sys.argv[1]))
