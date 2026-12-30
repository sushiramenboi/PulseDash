"""Build the offline bundle and GitHub release assets on macOS without uploading."""
from hashlib import sha256
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
from tempfile import TemporaryDirectory
from zipfile import ZipFile, ZIP_DEFLATED

ROOT = Path(__file__).resolve().parents[1]
GO = shutil.which("go") or str(ROOT.parent/".dev/tools/go/bin/go")
VERSION = re.search(r'const Version = "([0-9.]+)"', (ROOT/"internal/dashboard/options.go").read_text())[1]
OUT = ROOT/"dist"/("v"+VERSION)
BUNDLE = OUT/f"PulseDash-{VERSION}-all-platforms.zip"
TARGETS = {"amd64":"x64","arm64":"arm64"}
INSTALL_TARGETS = ("macos", "linux-x64", "linux-arm64")
SHELL = """#!/bin/sh
set -eu
here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
case "$(uname -s)" in
 Darwin) exec "$here/bin/macos/pulse" "$@" ;;
 Linux)
   case "$(uname -m)" in
     x86_64|amd64) arch=x64 ;;
     arm64|aarch64) arch=arm64 ;;
     *) echo "PulseDash requires x64 or ARM64 Linux." >&2; exit 1 ;;
   esac
   exec "$here/bin/linux-$arch/pulse" "$@" ;;
 *) echo "Use pulse.cmd on Windows." >&2; exit 1 ;;
esac
"""
WIN = r"""@echo off
setlocal
set "arch=%PROCESSOR_ARCHITECTURE%"
if defined PROCESSOR_ARCHITEW6432 set "arch=%PROCESSOR_ARCHITEW6432%"
if /I "%arch%"=="AMD64" goto x64
if /I "%arch%"=="ARM64" goto arm
echo PulseDash requires x64 or ARM64 Windows.
exit /b 1
:x64
"%~dp0bin\windows-x64\pulse.exe" %*
exit /b %errorlevel%
:arm
"%~dp0bin\windows-arm64\pulse.exe" %*
exit /b %errorlevel%
"""

def run(*args,**kwargs):
    return subprocess.run(args,cwd=ROOT,check=True,**kwargs)

def digest(path):
    return sha256(path.read_bytes()).hexdigest()

def stage_installer(root):
    # Pin the exact, signed or statically linked binaries from this build.
    # Only the release copy changes. Maintainers can review and copy it back.
    script = (ROOT / "install.sh").read_text()
    script, count = re.subn(r"(?m)^version='[^']*'$", f"version='{VERSION}'", script)
    assert count == 1
    for platform in INSTALL_TARGETS:
        binary = root / "bin" / platform / "pulse"
        asset = "pulse-" + platform
        pattern = rf"(?m)^  {re.escape(asset)}\) expected='[0-9a-f]{{64}}' ;;$"
        script, count = re.subn(pattern, f"  {asset}) expected='{digest(binary)}' ;;", script)
        assert count == 1, asset
    installer = root / "install.sh"
    installer.write_text(script)
    installer.chmod(0o755)
    run("sh", "-n", installer)

def target(osname,arch,dest):
    env=dict(os.environ,GOOS=osname,GOARCH=arch,CGO_ENABLED="1" if osname=="darwin" else "0",
             GOFLAGS="",GOWORK="off",GOTOOLCHAIN="local",GOPROXY="off",MACOSX_DEPLOYMENT_TARGET="13.0")
    if osname=="darwin":
        # Give cgo a distinct cache key for the deployment target.
        env["CGO_CFLAGS"]="-O2 -g -mmacosx-version-min=13.0"
    print(f"Checking {osname}/{arch}",flush=True)
    run(GO,"vet","./...",env=env)
    run(GO,"build","-trimpath","-buildvcs=false","-ldflags=-s -w","-o",dest,"./cmd/pulse",env=env)
    metadata=run(GO,"version","-m",dest,stdout=subprocess.PIPE,text=True).stdout
    assert all(pair in metadata for pair in ("GOOS="+osname,"GOARCH="+arch,"CGO_ENABLED="+env['CGO_ENABLED']))
    return dest

def bundle():
    if sys.platform!="darwin":
        raise SystemExit("Use macOS for release builds. Single-platform builds use go build ./cmd/pulse.")
    OUT.mkdir(parents=True,exist_ok=True)
    with TemporaryDirectory() as scratch:
        tmp=Path(scratch)
        mac=[]
        root=tmp/"PulseDash"
        binaries=root/"bin"
        for osname in ("darwin","linux","windows"):
            for arch,label in TARGETS.items():
                if osname=="darwin":
                    mac.append(target(osname,arch,tmp/f"mac-{label}"))
                else:
                    name="pulse.exe" if osname=="windows" else "pulse"
                    dest=binaries/f"{osname}-{label}"/name
                    dest.parent.mkdir(parents=True)
                    target(osname,arch,dest)
        fat=binaries/"macos"/"pulse"
        fat.parent.mkdir()
        run("lipo","-create",*mac,"-output",fat)
        run("codesign","--force","--sign","-","--timestamp=none","--identifier","local.pulsedash",fat)
        run("codesign","--verify","--all-architectures",fat)
        assert set(run("lipo","-archs",fat,stdout=subprocess.PIPE,text=True).stdout.split())=={"arm64","x86_64"}
        run(fat,"--version")
        for name in ("README.md","Start.command","Demo.command","go.mod","Makefile",".gitignore"):
            shutil.copyfile(ROOT/name,root/name)
        for folder,pat in (("examples","*.example.json"),("docs","*.md"), ("docs", "*.svg"),("cmd","*.go"),("internal","*.go"),("scripts","*.py"),("internal/dashboard","probe.py"),("internal/dashboard","probe.ps1")):
            for src in (ROOT/folder).rglob(pat):
                assert src.is_file() and not src.is_symlink() and ROOT in src.resolve().parents
                dest=root/src.relative_to(ROOT)
                dest.parent.mkdir(parents=True,exist_ok=True)
                shutil.copyfile(src,dest)
        (root/"pulse").write_text(SHELL)
        (root/"pulse.cmd").write_bytes(WIN.replace("\n","\r\n").encode("ascii"))
        for name in ("pulse","Start.command","Demo.command"):
            (root/name).chmod(0o755)
        for p in binaries.rglob("pulse"):
            p.chmod(0o755)
        stage_installer(root)
        files=sorted(p for p in root.rglob("*") if p.is_file())
        manifest="".join(f"{digest(p)}  {p.relative_to(root)}\n" for p in files)
        (root/"SHA256SUMS").write_text(manifest)
        files.append(root/"SHA256SUMS")
        run(root/"pulse","validate","--fleet",root/"examples/mixed.example.json")
        with ZipFile(tmp/BUNDLE.name,"w",ZIP_DEFLATED,compresslevel=7) as z:
            for p in files:
                z.write(p,str(p.relative_to(tmp)))
        with ZipFile(tmp/BUNDLE.name) as z:
            assert z.testzip() is None and len(z.namelist())==len(files)
            for p in files:
                assert z.read(str(p.relative_to(tmp)))==p.read_bytes()
        for src in sorted(binaries.rglob("*")):
            if src.is_file():
                dst=OUT/src.relative_to(root)
                dst.parent.mkdir(parents=True,exist_ok=True)
                shutil.copy(src,dst)
        shutil.copyfile(tmp/BUNDLE.name,BUNDLE)
        assets = [BUNDLE, OUT / "install.sh"]
        shutil.copy(root / "install.sh", OUT / "install.sh")
        for platform in INSTALL_TARGETS:
            asset = OUT / ("pulse-" + platform)
            shutil.copy(binaries / platform / "pulse", asset)
            assets.append(asset)
        (OUT/"SHA256SUMS").write_text("".join(f"{digest(p)}  {p.name}\n" for p in assets))
        print(f"Verified {len(files)} files in {BUNDLE.name}")

if __name__=="__main__":
    bundle()
