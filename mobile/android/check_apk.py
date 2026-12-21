"""Check the built APK's device compatibility and launch declarations."""
import os
from pathlib import Path
import subprocess
import unittest


class ApkContract(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        sdk = Path(os.environ["ANDROID_HOME"])
        aapt = sdk / "build-tools" / "35.0.0" / "aapt"
        apk = Path(__file__).parent / "app/build/outputs/apk/debug/app-debug.apk"
        cls.badging = subprocess.run(
            [str(aapt), "dump", "badging", str(apk)],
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
        self.assertIn("targetSdkVersion:'35'", self.badging)


if __name__ == "__main__":
    unittest.main()
