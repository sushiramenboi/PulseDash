"""Run the documented one-liner against staged release files, offline."""
import os
from pathlib import Path
import platform
import subprocess
from tempfile import TemporaryDirectory

from release import BUNDLE, INSTALL_TARGETS, OUT, ROOT, VERSION, digest


INSTALLER = OUT / "install.sh"
BASE = "https://github.com/sushiramenboi/PulseDash/releases"
COMMAND = (ROOT / "README.md").read_text().split("```sh\n", 1)[1].splitlines()[0]


def check_assets():
    assert COMMAND in (ROOT / "docs/guide.md").read_text()
    assert f"{BASE}/latest/download/install.sh" in COMMAND
    manifest = (OUT / "SHA256SUMS").read_text()
    files = [BUNDLE, INSTALLER] + [OUT / ("pulse-" + p) for p in INSTALL_TARGETS]
    assert manifest == "".join(f"{digest(f)}  {f.name}\n" for f in files)
    for target in INSTALL_TARGETS:
        assert digest(OUT / ("pulse-" + target)) == digest(OUT / "bin" / target / "pulse")
    print("PASS   release checksums and standalone binaries match the bundle")


def stub(path, script):
    path.write_text("#!/bin/sh\nset -eu\n" + script + "\n")
    path.chmod(0o755)


def check_install(system, machine, target, shell):
    with TemporaryDirectory(prefix="pulse home ") as directory:
        home = Path(directory)
        tools = home / "tools"
        tools.mkdir()
        stub(tools / "uname", 'case "$1" in -s) echo "$SYSTEM";; -m) echo "$CPU";; esac')
        stub(tools / "curl", '''if [ "$1" = "-fsSL" ]; then
    for arg do url=$arg; done
    [ "$url" = "$BASE/latest/download/install.sh" ]
    cat "$SCRIPT"
else
    while [ "$1" != "--output" ]; do shift; done
    [ "$3" = "$URL" ]
    cp "$FILE" "$2"
fi''')
        asset = OUT / ("pulse-" + target)
        dest = home / ".local/bin/pulse"
        rc = home / f".{shell}rc"
        rc.write_text("# existing settings\n")
        env = dict(HOME=directory, SHELL=f"/bin/{shell}", SYSTEM=system, CPU=machine,
                   PATH=f"{tools}:/usr/bin:/bin", BASE=BASE, SCRIPT=str(INSTALLER),
                   FILE=str(asset), URL=f"{BASE}/download/v{VERSION}/{asset.name}")

        def install(ok=True, **changes):
            result = subprocess.run(["sh"], input=INSTALLER.read_text(), cwd=directory,
                                    env=dict(env, **changes), text=True, capture_output=True, timeout=15)
            assert (result.returncode == 0) == ok, result.stdout + result.stderr
            return result.stderr

        bad = home / "corrupt"
        bad.write_text("incomplete")
        assert "mismatch" in install(False, FILE=str(bad))
        install(False, CPU="i686")
        dest.symlink_to(bad)
        install(False)
        assert dest.is_symlink() and bad.read_text() == "incomplete"
        dest.unlink()
        dest.write_text("unrelated")
        install(False)
        assert dest.read_text() == "unrelated"
        dest.unlink()
        stub(tools / "pulse", "exit 1")
        assert "already on PATH" in install(False)
        (tools / "pulse").unlink()
        assert not dest.exists() and rc.read_text() == "# existing settings\n"

        def session(command):
            return subprocess.check_output([env["SHELL"], "-c", "set -eo pipefail\n" + command],
                                           cwd=directory, env=env, text=True, timeout=20).splitlines()[-1]

        assert session(COMMAND + "\ncd /\ncommand -v pulse") == str(dest)
        assert os.access(dest, os.X_OK) and digest(dest) == digest(asset)
        install(FILE="/missing")  # No download when the current binary matches.
        assert rc.read_text().startswith("# existing settings\n")
        for profile in ([rc, home / ".profile"] if shell == "bash" else [rc]):
            assert profile.read_text().count("# PulseDash user bin") == 1
            assert session(f'. "$HOME/{profile.name}"\ncd /\ncommand -v pulse') == str(dest)
        dest.write_text("old release")
        (dest.parent / ".pulsedash.sha256").write_text(digest(dest) + "\n")
        install(False, FILE=str(bad))
        assert dest.read_text() == "old release"
        install()
        assert digest(dest) == digest(asset)
        assert not list(dest.parent.glob(".pulsedash.*/*"))
        if system == platform.system() and machine == platform.machine():
            assert session(f'. "$HOME/{rc.name}"\ncd /\npulse --version').startswith(f"PulseDash {VERSION} ")
        print("PASS  ", system, machine, shell, "install, PATH, repeat, upgrade and failure handling")


if __name__ == "__main__":
    check_assets()
    check_install("Linux", "x86_64", "linux-x64", "bash")
    check_install("Linux", "aarch64", "linux-arm64", "zsh")
    check_install("Darwin", "arm64", "macos", "zsh")
    check_install("Darwin", "x86_64", "macos", "bash")
