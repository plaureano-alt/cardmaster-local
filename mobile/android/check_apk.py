"""Check the built APK's device compatibility and launch declarations."""
import os
from pathlib import Path
import struct
import subprocess
import unittest
import zipfile


class ApkContract(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.sdk = Path(os.environ["ANDROID_HOME"])
        aapt = cls.sdk / "build-tools" / "35.0.0" / "aapt"
        cls.apk = Path(__file__).parent / "app/build/outputs/apk/debug/app-debug.apk"
        cls.badging = subprocess.run(
            [str(aapt), "dump", "badging", str(cls.apk)],
            check=True, capture_output=True, text=True
        ).stdout

    def test_device_features_are_optional(self):
        for feature in ("android.hardware.touchscreen", "android.hardware.leanback",
                        "android.hardware.wifi"):
            with self.subTest(feature=feature):
                self.assertIn(f"uses-feature-not-required: name='{feature}'", self.badging)
                self.assertNotIn(f"uses-feature: name='{feature}'", self.badging)

    def test_launchers_and_device_architectures(self):
        self.assertIn("launchable-activity:", self.badging)
        self.assertIn("leanback-launchable-activity:", self.badging)
        self.assertIn("native-code: 'arm64-v8a' 'x86_64'", self.badging)
        self.assertIn("sdkVersion:'24'", self.badging)
        self.assertIn("targetSdkVersion:'36'", self.badging)

    def test_16kb_page_size_alignment(self):
        zipalign = self.sdk / "build-tools" / "35.0.0" / "zipalign"
        subprocess.run([str(zipalign), "-c", "-P", "16", "4", str(self.apk)], check=True)
        with zipfile.ZipFile(self.apk) as zf:
            sos = [name for name in zf.namelist() if name.endswith(".so")]
            self.assertTrue(sos, "expected native .so libraries in APK")
            for name in sos:
                data = zf.read(name)
                self.assertEqual(data[:4], b"\x7fELF", f"{name} is not an ELF file")
                self.assertEqual(data[4], 2, f"{name} is not ELF64")
                e_phoff = struct.unpack_from("<Q", data, 32)[0]
                e_phentsize, e_phnum = struct.unpack_from("<HH", data, 54)
                loads = 0
                for idx in range(e_phnum):
                    off = e_phoff + idx * e_phentsize
                    p_type, _flags, _p_off, _vaddr, _paddr, _filesz, _memsz, p_align = struct.unpack_from(
                        "<IIQQQQQQ", data, off
                    )
                    if p_type == 1:  # PT_LOAD
                        loads += 1
                        self.assertGreaterEqual(
                            p_align, 16384,
                            f"{name} PT_LOAD[{idx}] align={p_align} < 16384"
                        )
                self.assertGreater(loads, 0, f"{name} has no PT_LOAD segments")


if __name__ == "__main__":
    unittest.main()
