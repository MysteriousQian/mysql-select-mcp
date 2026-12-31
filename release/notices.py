"""Collect notices for the Go runtime and the modules linked into the helper."""
from pathlib import Path
import subprocess


def go(*args):
    return subprocess.check_output(["go", *args], text=True).strip()


def include(title, files):
    print(title)
    print("=" * len(title))
    for path in files:
        print(path.read_text().strip(), "\n")


goroot = Path(go("env", "GOROOT"))
license_file = goroot / "LICENSE"
if not license_file.is_file():  # Homebrew's libexec layout
    license_file = goroot.parent / "LICENSE"
include(go("env", "GOVERSION"), [license_file])

fmt = "{{if and .Module (not .Module.Main)}}{{.Module.Path}}\t{{.Module.Version}}\t{{.Module.Dir}}{{end}}"
records = go("list", "-tags", "standalone", "-deps", "-f", fmt, ".")
for row in sorted(set(records.splitlines())):
    name, version, directory = row.split("\t", 2)
    root = Path(directory)
    files = [root / n for n in ("LICENSE", "LICENSE.txt", "COPYING", "NOTICE", "PATENTS")]
    files.extend(sorted((root / "LICENSES").glob("*")))
    files = [f for f in files if f.is_file()]
    if not files:
        raise SystemExit(f"Check third-party notices for {name}")
    include(name + " " + version, files)
