"""Package two native pilot builds for UniClipboard's desktop installer."""

import argparse
import hashlib
import io
from pathlib import Path
import subprocess
import tarfile

ROOT = Path(__file__).resolve().parent


def digest(data):
    return hashlib.sha256(data).hexdigest()


def artifact(output, binary, system, arch):
    metadata = subprocess.check_output(["go", "version", "-m", binary], text=True)
    for field in (
        "path\tgithub.com/uniclipboard/unic/plugins/privatenetwork/cmd/plugin",
        f"GOOS={system}",
        f"GOARCH={arch}",
    ):
        if field not in metadata:
            raise ValueError(f"Expected {system}/{arch} private network plugin")
    name = "private-network.exe" if system == "windows" else "private-network"
    asset = output / f"private-network-{system}-{arch}.tar.gz"
    data = binary.read_bytes()
    entry = tarfile.TarInfo(name)
    entry.mode = 0o700
    entry.size = len(data)
    with tarfile.open(asset, "w:gz") as archive:
        archive.addfile(entry, io.BytesIO(data))
    return f"""
[[artifacts]]
goos = "{system}"
goarch = "{arch}"
release = "v1.0.0"
asset = "{asset.name}"
executable = "{name}"
sha256 = "{digest(asset.read_bytes())}"
"""


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("windows_amd64", type=Path)
    cli.add_argument("darwin_arm64", type=Path)
    cli.add_argument("output", type=Path)
    args = cli.parse_args()
    args.output.mkdir(parents=True, exist_ok=False)
    schema = (ROOT / "settings.schema.json").read_bytes()
    manifest = f"""manifest_version = 1
id = "private.network"
name = "Private network"
summary = "Sync directly with approved devices over the existing Tailscale connection."
icon = "shield"
version = "1.0.0"
api_version = 1
kind = "go"
module = "github.com/uniclipboard/unic"
package = "./plugins/privatenetwork/cmd/plugin"
capabilities = ["sync_backend"]
transport_kind = "peer_sessions"
settings_schema = "settings.schema.json"
settings_sha256 = "{digest(schema)}"
"""
    manifest += artifact(args.output, args.windows_amd64, "windows", "amd64")
    manifest += artifact(args.output, args.darwin_arm64, "darwin", "arm64")
    (args.output / "spec.toml").write_text(manifest, encoding="utf-8", newline="\n")
    (args.output / "settings.schema.json").write_bytes(schema)


if __name__ == "__main__":
    main()
