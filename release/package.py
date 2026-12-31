"""Build standalone, credential-free archives. Run from the repository root."""
import gzip
import hashlib
import io
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
os.chdir(ROOT)
VERSION = re.search(r'^const version = "([0-9]+\.[0-9]+\.[0-9]+)"$', Path("main.go").read_text(), re.M)[1]
TAG = "v" + VERSION
if len(sys.argv) != 2 or sys.argv[1] != TAG:
    raise SystemExit(f"Use python3 release/package.py {TAG} for this revision")
out = Path("dist")
out.mkdir(exist_ok=True)
if any(out.iterdir()):
    raise SystemExit("dist/ must be empty. Move previous packages away first.")

template = Path("connections.example.json").read_bytes()
config = json.loads(template)
if config["include_user_connections"] or not config["connections"] or any(
    item.get("password") or item.get("tls_cert_sha256") or not item.get("disabled")
    for item in config["connections"]
):
    raise SystemExit("Refusing to distribute active connections or credentials")

notices = subprocess.check_output([sys.executable, "release/notices.py"])
readme = Path("README.md").read_bytes()
# Pack an explicit list of files. Do not traverse the user's project or home directory.
def archive(name, executable, binary, windows):
    files = [
        (executable, binary, 0o755),
        ("connections.example.json", template, 0o600),
        ("README.md", readme, 0o644),
        ("THIRD_PARTY_NOTICES.txt", notices, 0o644),
    ]
    if windows:
        path = out / (name + ".zip")
        with zipfile.ZipFile(path, "w") as z:
            for filename, data, mode in files:
                info = zipfile.ZipInfo(name + "/" + filename)
                info.create_system = 3
                info.external_attr = (0o100000 | mode) << 16
                z.writestr(info, data, compress_type=zipfile.ZIP_DEFLATED)
    else:
        path = out / (name + ".tar.gz")
        with path.open("wb") as raw, gzip.GzipFile(fileobj=raw, filename="", mode="wb", mtime=0, compresslevel=6) as gz:
            with tarfile.open(mode="w|", fileobj=gz) as tar:
                for filename, data, mode in files:
                    info = tarfile.TarInfo(name + "/" + filename)
                    info.size, info.mode = len(data), mode
                    tar.addfile(info, io.BytesIO(data))
    return path


host = subprocess.check_output(["go", "env", "GOHOSTOS", "GOHOSTARCH"], text=True).split()
checked = False
with tempfile.TemporaryDirectory() as directory:
    tmp = Path(directory)
    for system in ("darwin", "linux", "windows"):
        for arch in ("arm64", "amd64"):
            platform = "macos" if system == "darwin" else system
            stem = f"mysql-readonly-mcp-{TAG}-{platform}-{arch}"
            windows = system == "windows"
            exe = "mysql-readonly-mcp" + (".exe" if windows else "")
            print("Building", stem, flush=True)
            subprocess.run([
                "go", "build", "-mod=readonly", "-tags", "standalone", "-trimpath",
                "-buildvcs=false", "-ldflags=-s -w", "-o", str(tmp / exe), "."
            ], env=dict(os.environ, GOOS=system, GOARCH=arch, CGO_ENABLED="0"), check=True)
            path = archive(stem, exe, (tmp / exe).read_bytes(), windows)
            if host == [system, arch]:
                shutil.unpack_archive(path, tmp)
                subprocess.run([sys.executable, "release/smoke.py", str(tmp / stem / exe), VERSION], check=True)
                checked = True
if not checked:
    raise SystemExit("No package was tested on this host")
(out / "connections.example.json").write_bytes(template)
with (out / "SHA256SUMS.txt").open("w") as sums:
    for path in sorted(out.iterdir()):
        if path.name != "SHA256SUMS.txt":
            print(hashlib.sha256(path.read_bytes()).hexdigest(), "  ", path.name, sep="", file=sums)
