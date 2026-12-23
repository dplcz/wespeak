"""Check the actual contents of the unsigned HAP, including both ELF libraries."""
import json
import pathlib
import re
import subprocess
import sys
import tempfile
import zipfile


def require(condition, message):
    if not condition:
        raise SystemExit(message)


with zipfile.ZipFile(sys.argv[1]) as hap, tempfile.TemporaryDirectory() as temp:
    require(hap.testzip() is None, "HAP integrity check failed")
    manifest = json.loads(hap.read("module.json"))
    require(manifest["app"]["bundleName"] == "org.wespeak.client", "Unexpected app")
    module = manifest["module"]
    require(module["mainElement"] == "EntryAbility" and module["deviceTypes"] == ["phone"],
            "Expected a phone entry module")
    permissions = {p["name"]: p for p in module["requestPermissions"]}
    require(set(permissions) == {"ohos.permission.MICROPHONE", "ohos.permission.INTERNET"},
            f"Unexpected permissions: {permissions}")
    require(permissions["ohos.permission.MICROPHONE"]["usedScene"] ==
            {"abilities": ["EntryAbility"], "when": "inuse"}, "Unexpected microphone scope")
    require(hap.getinfo("ets/modules.abc").file_size > 0, "Missing compiled ArkTS")
    symbols = ("WeSpeakEpoch", "WeSpeakCall", "WeSpeakStop")
    for name, dependencies in [
        ("libwespeak.so", {"libwespeak_core.so", "libace_napi.z.so"}),
        ("libwespeak_core.so", {"libohaudio.so"}),
    ]:
        path = pathlib.Path(temp) / name
        path.write_bytes(hap.read(f"libs/arm64-v8a/{name}"))
        elf = subprocess.check_output(["readelf", "-h", "-l", "-d", "-W", "--dyn-syms", path],
                                      text=True, env={"LC_ALL": "C", "PATH": "/usr/bin:/bin"})
        require(re.search(r"Machine:\s+AArch64", elf), f"{name} must be arm64")
        needed = set(re.findall(r"\(NEEDED\).*?\[(.+?)\]", elf))
        require(dependencies <= needed, f"Missing dependencies: {dependencies - needed}")
        require(not any("/" in dep or dep in {"libc.so.6", "libpulse.so.0"} for dep in needed),
                f"Unexpected system dependencies: {needed}")
        require("(INIT_ARRAY)" in elf, f"Missing initializers: {name}")
        if name == "libwespeak_core.so":
            # A dynamically loaded Go runtime needs dynamic TLS on arm64.
            relocations = subprocess.check_output(["readelf", "-rW", path], text=True)
            require(re.search(r"^\s*TLS\s", elf, re.MULTILINE) and "TLSDESC" in relocations,
                    "Missing Go dynamic TLS")
            require(not re.search("STATIC_TLS|TEXTREL", elf) and "R_AARCH64_TLS_TPREL" not in relocations,
                    "Unexpected static TLS or text relocations")
            for symbol in symbols:
                require(re.search(r"GLOBAL\s+DEFAULT\s+\d+\s+" + symbol + r"\b", elf),
                        f"Missing exported symbol: {symbol}")
        else:
            for symbol in (*symbols, "napi_module_register"):
                require(re.search(r"UND\s+" + symbol + r"\b", elf), f"Missing import: {symbol}")
        print(f"Verified {name}, arm64, dependencies: {sorted(needed)}")
