#!/usr/bin/env python3
"""Generate and Ed25519-sign OTA catalog manifest.json (+ manifest.json.sig)."""

from __future__ import annotations

import argparse
import base64
import gzip
import hashlib
import json
import os
import subprocess
import tempfile
from pathlib import Path


def _sha256_file(path: Path) -> tuple[str, int]:
    h = hashlib.sha256()
    total = 0
    with open(path, "rb") as f:
        while True:
            chunk = f.read(1 << 16)
            if not chunk:
                break
            h.update(chunk)
            total += len(chunk)
    return h.hexdigest(), total


def _sha256_gzip_uncompressed(gz_path: Path) -> tuple[str, int]:
    h = hashlib.sha256()
    total = 0
    with gzip.open(gz_path, "rb") as f:
        while True:
            chunk = f.read(1 << 16)
            if not chunk:
                break
            h.update(chunk)
            total += len(chunk)
    return h.hexdigest(), total


def _ed25519_pkcs8_pem_from_seed(seed_bytes: bytes) -> str:
    # RFC 8410 ASN.1 PKCS#8 wrapper for a 32-byte Ed25519 private seed:
    # SEQUENCE { INTEGER 0, SEQUENCE { OID 1.3.101.112 }, OCTET STRING { OCTET STRING seed } }
    prefix = bytes.fromhex("302e020100300506032b657004220420")
    der = prefix + seed_bytes
    b64 = base64.encodebytes(der).decode("ascii").strip()
    return f"-----BEGIN PRIVATE KEY-----\n{b64}\n-----END PRIVATE KEY-----\n"


def _sign_bytes(manifest_path: Path, sig_path: Path, key_pem: Path | None, key_hex: str | None) -> None:
    if not key_pem and not key_hex:
        raise ValueError("must supply either --private-key-pem or --private-key-hex")

    if key_pem is None and key_hex is not None:
        seed = bytes.fromhex(key_hex.strip())
        if len(seed) != 32:
            raise ValueError(f"expected 32-byte Ed25519 seed hex, got {len(seed)} bytes")
        fd, tmp_pem = tempfile.mkstemp(suffix=".pem")
        os.close(fd)
        Path(tmp_pem).write_text(_ed25519_pkcs8_pem_from_seed(seed), encoding="utf-8")
        try:
            _sign_bytes(manifest_path, sig_path, Path(tmp_pem), None)
        finally:
            Path(tmp_pem).unlink(missing_ok=True)
        return

    try:
        from cryptography.hazmat.primitives.serialization import load_pem_private_key

        priv = load_pem_private_key(key_pem.read_bytes(), password=None)
        sig = priv.sign(manifest_path.read_bytes())
        sig_path.write_bytes(sig)
        return
    except ImportError:
        pass

    subprocess.run(
        [
            "openssl", "pkeyutl", "-sign", "-rawin",
            "-inkey", str(key_pem),
            "-in", str(manifest_path),
            "-out", str(sig_path),
        ],
        check=True,
    )


def main() -> int:
    ap = argparse.ArgumentParser(description="Create and Ed25519-sign catalog manifest.json")
    ap.add_argument("--catalog-gz", type=Path, required=True, help="Path to catalog.db.gz")
    ap.add_argument("--meta", type=Path, required=True, help="Path to catalog.meta.json")
    ap.add_argument("--download-url", required=True, help="HTTPS download URL for catalog.db.gz")
    ap.add_argument("--out-manifest", type=Path, required=True, help="Output path for manifest.json")
    ap.add_argument("--out-sig", type=Path, default=None, help="Output path for signature (default: <manifest>.sig)")
    ap.add_argument("--private-key-pem", type=Path, default=None, help="Ed25519 private key PEM path")
    ap.add_argument("--private-key-hex", default=None, help="32-byte Ed25519 private seed hex (or env DDO_CATALOG_SIGNING_KEY_HEX)")
    args = ap.parse_args()

    meta = json.loads(args.meta.read_text(encoding="utf-8"))
    comp_sha, comp_bytes = _sha256_file(args.catalog_gz)
    uncomp_sha, uncomp_bytes = _sha256_gzip_uncompressed(args.catalog_gz)

    manifest = {
        "schema_version": meta.get("schema_version", 1),
        "catalog_version": meta["catalog_version"],
        "built_at": meta.get("built_at", ""),
        "ddobuilder_commit": meta.get("ddobuilder_commit", ""),
        "ddobuilder_version": meta.get("ddobuilder_version", ""),
        "min_app_version": meta.get("min_app_version", "0.5.0"),
        "content_hash": meta.get("content_hash", ""),
        "registry_lineage_id": meta.get("registry_lineage_id", ""),
        "download_url": args.download_url,
        "compressed_sha256": comp_sha,
        "compressed_bytes": comp_bytes,
        "uncompressed_sha256": uncomp_sha,
        "uncompressed_bytes": uncomp_bytes,
    }

    args.out_manifest.parent.mkdir(parents=True, exist_ok=True)
    args.out_manifest.write_text(json.dumps(manifest, indent=2, sort_keys=True) + "\n", encoding="utf-8")

    sig_path = args.out_sig or Path(str(args.out_manifest) + ".sig")
    key_hex = args.private_key_hex or os.environ.get("DDO_CATALOG_SIGNING_KEY_HEX")
    _sign_bytes(args.out_manifest, sig_path, args.private_key_pem, key_hex)
    print(f"Wrote {args.out_manifest} and signature {sig_path} (catalog v{manifest['catalog_version']})")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
