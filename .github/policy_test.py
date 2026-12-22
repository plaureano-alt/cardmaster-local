import hashlib
import json
import os
import plistlib
import shutil
import subprocess
import sys
import tempfile
import textwrap
import unittest
from pathlib import Path

CHECK = Path(__file__).with_name("policy.py")
PACKAGES = ("bridge", "gamestage", "hub", "king", "live", "plugin", "protocol", "sueca", "ws")
MARKER = "-".join(("online", "only")) + ":"


class PolicyTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        for name in PACKAGES:
            (self.root / "server" / name).mkdir(parents=True)
        (self.root / "client").mkdir()
        for name in ("local-features.mjs", "index.html", "icon.svg", "styles.css"):
            (self.root / "client" / name).write_text("ok", encoding="utf-8")
        (self.root / "go.mod").write_text("module sample\n\ngo 1.21\n", encoding="utf-8")

    def check(self, allowed):
        result = subprocess.run([sys.executable, str(CHECK), str(self.root)], capture_output=True, text=True)
        self.assertEqual(result.returncode == 0, allowed, result.stdout + result.stderr)

    def test_valid_tree(self):
        self.check(True)

    def test_mobile_is_an_allowed_root(self):
        (self.root / "mobile").mkdir()
        self.check(True)
        (self.root / "unexpected").mkdir()
        self.check(False)

    def test_release_workflow_builds_macos_universal_sidecar_and_bundle(self):
        workflow = Path(__file__).with_name("workflows").joinpath("release.yml").read_text()
        for required in ("universal-apple-darwin", "aarch64-apple-darwin", "x86_64-apple-darwin",
                         "rustup target add", "lipo -create", "cargo tauri build --target"):
            self.assertIn(required, workflow)
        verify = workflow.split("  verify:\n", 1)[1].split("  desktop-release:\n", 1)[0]
        desktop = workflow.split("  desktop-release:\n", 1)[1].split("  apple-store-release:\n", 1)[0]
        self.assertIn("go-version: '1.26'", verify)
        self.assertIn("go-version: '1.26'", desktop)
        self.assertIn("check-developer-id.sh desktop/binaries/locald-universal-apple-darwin", desktop)
        self.assertIn('check-developer-id.sh "${apps[0]}"', desktop)
        self.assertIn('check-developer-id.sh "${apps[0]}/Contents/MacOS/locald"', desktop)

    def test_apple_release_workflow_includes_required_build_and_signing_steps(self):
        workflow = Path(__file__).with_name("workflows").joinpath("release.yml").read_text()
        for required in ("apple-store-release:", "mobile/applebind", "go test -race ./...",
                         "gomobile bind -target=ios,iossimulator,macos", "swift test",
                         "CardMasterLocal-macOS", "CardMasterLocal-iOS",
                         "generic/platform=macOS", "generic/platform=iOS",
                         "CODE_SIGNING_ALLOWED=NO", "codesign --verify --deep --strict",
                         "notarytool submit", "check-notary-result.py", "stapler staple"):
            self.assertIn(required, workflow)
        for required in ("xcodebuild -exportArchive", "3rd Party Mac Developer Installer",
                         "CardMasterLocal-macOS.pkg", "pkgutil --check-signature",
                         "export-macos/*.pkg", "export-ios/*.ipa"):
            self.assertIn(required, workflow)

    def test_desktop_bundle_maps_license_files_to_flat_resource_names(self):
        root = Path(__file__).resolve().parents[1]
        config = json.loads((root / "desktop/tauri.conf.json").read_text())
        self.assertEqual(config["bundle"]["resources"], {
            "../LICENSE": "LICENSE",
            "../client/assets/cards/ATTRIBUTION.md": "CARDS-ATTRIBUTION.md",
        })

    def test_store_export_uses_platform_profiles_and_rejects_bad_package(self):
        workflow = Path(__file__).with_name("workflows").joinpath("release.yml").read_text()
        step = workflow.split("      - name: Export Store packages\n", 1)[1]
        script = textwrap.dedent(step.split("        run: |\n", 1)[1].split("      - uses:", 1)[0])
        tools = self.root / "tools"
        tools.mkdir()
        xcode = tools / "xcodebuild"
        xcode.write_text('''#!/usr/bin/env python3
import os, pathlib, shutil, sys
args = sys.argv[1:]
assert args[0] == "-exportArchive"
archive = pathlib.Path(args[args.index("-archivePath") + 1])
options = pathlib.Path(args[args.index("-exportOptionsPlist") + 1])
output = pathlib.Path(args[args.index("-exportPath") + 1])
output.mkdir()
shutil.copyfile(options, output / "used.plist")
platform = "macOS" if "macOS" in archive.name else "iOS"
if os.environ.get("MISSING_PACKAGE") != platform:
    (output / ("CardMasterLocal-" + platform + (".pkg" if platform == "macOS" else ".ipa"))).touch()
''')
        xcode.chmod(0o755)
        pkgutil = tools / "pkgutil"
        pkgutil.write_text('''#!/bin/bash
[ "$1" = --check-signature ] && [ -f "$2" ] || exit 2
exit "${BAD_SIGNATURE:-0}"
''')
        pkgutil.chmod(0o755)
        for case, overrides, succeeds in (("ok", {}, True),
                                          ("missing", {"MISSING_PACKAGE": "macOS"}, False),
                                          ("signature", {"BAD_SIGNATURE": "1"}, False),
                                          ("missing-ios", {"MISSING_PACKAGE": "iOS"}, False)):
            with self.subTest(case=case):
                run = self.root / case
                run.mkdir()
                env = os.environ | {"PATH": str(tools) + os.pathsep + os.environ["PATH"],
                                    "RUNNER_TEMP": str(run), "STORE_MACOS_UUID": "mac-profile",
                                    "STORE_IOS_UUID": "ios-profile"} | overrides
                result = subprocess.run(["bash", "-c", script], env=env,
                                        capture_output=True, text=True)
                self.assertEqual(result.returncode == 0, succeeds, result.stderr)
                if succeeds:
                    common = {"destination": "export", "method": "app-store-connect",
                              "signingStyle": "manual", "teamID": "6VSGV745RU",
                              "signingCertificate": "Apple Distribution"}
                    for platform, directory, profile in (("macOS", "export-macos", "mac-profile"),
                                                          ("iOS", "export-ios", "ios-profile")):
                        expected = common | {"provisioningProfiles": {
                            "com.plaureano.cardmaster.local": profile}}
                        if platform == "macOS":
                            expected["installerSigningCertificate"] = "3rd Party Mac Developer Installer"
                        with (run / directory / "used.plist").open("rb") as stream:
                            self.assertEqual(plistlib.load(stream), expected)
                if case == "signature":
                    self.assertFalse((run / "export-ios").exists())

    def test_collector_copies_license_documents_and_checksums(self):
        bundle = self.root / "bundle"
        bundle.mkdir()
        (bundle / "sample.dmg").write_bytes(b"bundle")
        (self.root / "LICENSE").write_bytes(b"license")
        cards = self.root / "client/assets/cards"
        cards.mkdir(parents=True)
        (cards / "ATTRIBUTION.md").write_bytes(b"attribution")
        script = Path(__file__).with_name("collect_artifacts.py")
        result = subprocess.run([sys.executable, str(script)], cwd=self.root,
                                env=os.environ | {"BUNDLE_ROOT": str(bundle)},
                                capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        output = self.root / "release-artifacts"
        expected = {"sample.dmg": b"bundle", "LICENSE": b"license",
                    "CARDS-ATTRIBUTION.md": b"attribution"}
        sums = (output / "SHA256SUMS.txt").read_text().splitlines()
        self.assertEqual(len(sums), len(expected))
        for name, data in expected.items():
            self.assertEqual((output / name).read_bytes(), data)
            self.assertIn(f"{hashlib.sha256(data).hexdigest()}  {name}", sums)

    def test_distribution_documents_must_match_sources(self):
        scripts = self.root / ".github"
        scripts.mkdir()
        check = scripts / "check-distribution-docs.sh"
        source = Path(__file__).with_name(check.name)
        self.assertTrue(source.is_file())
        shutil.copy(source, check)
        (self.root / "LICENSE").write_bytes(b"license")
        cards = self.root / "client/assets/cards"
        cards.mkdir(parents=True)
        (cards / "ATTRIBUTION.md").write_bytes(b"attribution")
        resources = self.root / "resources"
        resources.mkdir()
        for name in ("ATTRIBUTION.md", "CARDS-ATTRIBUTION.md"):
            with self.subTest(name=name):
                license_path = resources / "LICENSE"
                attribution_path = resources / name
                license_path.write_bytes(b"license")
                attribution_path.write_bytes(b"attribution")
                command = ["bash", str(check), str(resources), name]
                self.assertEqual(subprocess.run(command, capture_output=True).returncode, 0)
                for path in (license_path, attribution_path):
                    path.write_bytes(b"wrong")
                    self.assertNotEqual(subprocess.run(command, capture_output=True).returncode, 0)
                    path.unlink()
                    self.assertNotEqual(subprocess.run(command, capture_output=True).returncode, 0)
                    path.write_bytes(b"license" if path == license_path else b"attribution")
                attribution_path.unlink()

    def test_direct_bundle_has_hardened_runtime_and_safe_unsigned_identity(self):
        root = Path(__file__).resolve().parents[1]
        config = json.loads((root / "desktop/tauri.conf.json").read_text())
        macos = config["bundle"]["macOS"]
        self.assertEqual(macos["minimumSystemVersion"], "12.0")
        self.assertIs(macos["hardenedRuntime"], True)
        self.assertIsNone(macos["entitlements"])
        workflow = (root / ".github/workflows/release.yml").read_text()
        self.assertIn("secrets.APPLE_SIGNING_IDENTITY || '-'", workflow)

    def test_apple_signing_preflight_rejects_partial_and_unsigned_tags(self):
        check = Path(__file__).with_name("apple-signing-check.sh")
        direct = ("APPLE_CERTIFICATE", "APPLE_CERTIFICATE_PASSWORD", "APPLE_SIGNING_IDENTITY",
                  "APPLE_API_KEY", "APPLE_API_ISSUER", "APPLE_API_KEY_P8")
        store = ("APPLE_DISTRIBUTION_CERTIFICATE", "APPLE_DISTRIBUTION_CERTIFICATE_PASSWORD",
                 "APPLE_STORE_INSTALLER_CERTIFICATE", "APPLE_STORE_INSTALLER_CERTIFICATE_PASSWORD",
                 "APPLE_STORE_MACOS_PROFILE", "APPLE_STORE_IOS_PROFILE")
        clean = {key: value for key, value in os.environ.items() if key not in direct + store}
        for mode, names in (("direct", direct), ("store", store)):
            cases = [((), "refs/heads/main", 0), (names, "refs/tags/v1", 0)]
            cases += [((name,), "refs/heads/main", 1) for name in names]
            cases += [(tuple(n for n in names if n != name), "refs/heads/main", 1)
                      for name in names]
            for present, ref, expected in cases:
                with self.subTest(mode=mode, present=present, ref=ref):
                    env = clean | {name: "synthetic" for name in present} | {"GITHUB_REF": ref}
                    result = subprocess.run(["bash", str(check), mode], env=env,
                                            capture_output=True, text=True)
                    self.assertEqual(result.returncode, expected, result.stderr)
                    if expected == 0:
                        self.assertEqual(result.stdout.strip(), f"enabled={'true' if present else 'false'}")
        result = subprocess.run(["bash", str(check), "direct"],
                                env=clean | {"GITHUB_REF": "refs/tags/v1"},
                                capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Tag releases require macOS Developer ID signing & notarization", result.stderr)
        result = subprocess.run(["bash", str(check), "store"],
                                env=clean | {"GITHUB_REF": "refs/tags/v1.0.0"},
                                capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Tag releases require Apple Store signing", result.stderr)

    def test_developer_id_verification_rejects_wrong_authority_or_team(self):
        tools = self.root / "tools"
        tools.mkdir()
        fake = tools / "codesign"
        fake.write_text('''#!/bin/bash
if [ "$1" = --arch ]; then shift 2; fi
if [ "$1" != "-dvv" ]; then exit 2; fi
printf '%s\\n' "$DETAILS" >&2
exit "${CODESIGN_EXIT:-0}"
''')
        fake.chmod(0o755)
        lipo = tools / "lipo"
        lipo.write_text('''#!/bin/bash
[ "$1" = -archs ] || exit 2
printf 'arm64 x86_64\\n'
''')
        lipo.chmod(0o755)
        script = Path(__file__).with_name("check-developer-id.sh")
        good = "Authority=Developer ID Application: Paulo Laureano (6VSGV745RU)\nTeamIdentifier=6VSGV745RU"
        cases = ((good, 0, True),
                 ("Authority=Developer ID Application: Paulo Laureano\nTeamIdentifier=OTHER", 0, False),
                 ("Authority=Developer ID Application: Paulo Laureano\nTeamIdentifier=6VSGV745RU-extra", 0, False),
                 ("Authority=Apple Distribution: Paulo Laureano\nTeamIdentifier=6VSGV745RU", 0, False),
                 ("Signature=adhoc\nTeamIdentifier=6VSGV745RU", 0, False),
                 (good, 1, False))
        for details, exit_code, allowed in cases:
            with self.subTest(details=details, exit_code=exit_code):
                env = os.environ | {"PATH": str(tools) + os.pathsep + os.environ["PATH"],
                                    "DETAILS": details, "CODESIGN_EXIT": str(exit_code)}
                result = subprocess.run(["bash", str(script), "synthetic"], env=env,
                                        capture_output=True, text=True)
                self.assertEqual(result.returncode == 0, allowed, result.stderr)

    def test_developer_id_verifies_all_universal_architectures_and_main_app_executable(self):
        tools = self.root / "tools"
        tools.mkdir()
        codesign = tools / "codesign"
        codesign.write_text('''#!/bin/bash
arch=default
if [ "$1" = --arch ]; then arch="$2"; shift 2; fi
[ "$1" = -dvv ] || exit 2
printf 'codesign %s %s\\n' "$arch" "$2" >> "$CALL_LOG"
if [ "$arch" = "${FAIL_SLICE:-}" ]; then exit 1; fi
if [ "$arch" = x86_64 ] && [ "${BAD_SLICE:-}" = team ]; then
  printf 'Authority=Developer ID Application: Paulo\\nTeamIdentifier=OTHER\\n' >&2
elif [ "$arch" = x86_64 ] && [ "${BAD_SLICE:-}" = authority ]; then
  printf 'Authority=Apple Distribution: Paulo\\nTeamIdentifier=6VSGV745RU\\n' >&2
else
  printf 'Authority=Developer ID Application: Paulo\\nTeamIdentifier=6VSGV745RU\\n' >&2
fi
''')
        lipo = tools / "lipo"
        lipo.write_text('''#!/bin/bash
[ "$1" = -archs ] || exit 2
printf 'lipo %s\\n' "$2" >> "$CALL_LOG"
printf '%s\\n' "${ARCHS-x86_64 arm64}"
exit "${LIPO_EXIT:-0}"
''')
        codesign.chmod(0o755)
        lipo.chmod(0o755)
        script = Path(__file__).with_name("check-developer-id.sh")
        log = self.root / "calls"
        env = os.environ | {"PATH": str(tools) + os.pathsep + os.environ["PATH"],
                            "CALL_LOG": str(log)}
        binary = self.root / "locald"
        binary.touch()
        for fault in ("team", "authority"):
            with self.subTest(fault=fault):
                result = subprocess.run(["bash", str(script), str(binary)],
                                        env=env | {"BAD_SLICE": fault},
                                        capture_output=True, text=True)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("x86_64", result.stderr)
        log.unlink()
        result = subprocess.run(["bash", str(script), str(binary)], env=env,
                                capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = log.read_text()
        self.assertIn(f"codesign default {binary}", calls)
        self.assertIn(f"codesign x86_64 {binary}", calls)
        self.assertIn(f"codesign arm64 {binary}", calls)
        for overrides in ({"LIPO_EXIT": "1"}, {"ARCHS": ""}, {"ARCHS": "arm64 .."},
                          {"FAIL_SLICE": "x86_64"}):
            with self.subTest(overrides=overrides):
                result = subprocess.run(["bash", str(script), str(binary)], env=env | overrides,
                                        capture_output=True, text=True)
                self.assertNotEqual(result.returncode, 0)
                self.assertTrue(result.stderr)

        app = self.root / "CardMaster Local.app"
        macos = app / "Contents" / "MacOS"
        macos.mkdir(parents=True)
        (app / "Contents" / "Info.plist").write_bytes(
            plistlib.dumps({"CFBundleExecutable": "CardMaster Local"}))
        executable = macos / "CardMaster Local"
        executable.touch()
        (macos / "locald").touch()
        log.unlink()
        result = subprocess.run(["bash", str(script), str(app)], env=env,
                                capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = log.read_text()
        self.assertIn(f"lipo {executable}", calls)
        self.assertIn(f"codesign x86_64 {app}", calls)
        self.assertIn(f"codesign arm64 {app}", calls)

    def test_shell_scripts_are_scanned_for_markers(self):
        path = self.root / ".github" / "script.sh"
        path.parent.mkdir(parents=True)
        path.write_text(MARKER)
        self.check(False)

    def test_forbidden_content_is_rejected_in_all_requested_source_types(self):
        tokens = ("pass" + "key", "bot" + "-api", "wa" + ".me",
                  "dupli" + "cate", ("re" + "dis").upper())
        for suffix in (".swift", ".pbxproj", ".yml", ".sh", ".go", ".svg"):
            path = self.root / "desktop" / ("source" + suffix)
            path.parent.mkdir(parents=True, exist_ok=True)
            for token in tokens:
                with self.subTest(suffix=suffix, token=token):
                    path.write_text(token)
                    self.check(False)
            path.unlink()

    def test_only_generated_applebind_xcframework_is_ignored(self):
        generated = self.root / "mobile/apple/Frameworks/Applebind.xcframework/Info.plist"
        generated.parent.mkdir(parents=True)
        generated.write_text("pass" + "key")
        self.check(True)
        rogue = self.root / "desktop/Rogue.xcframework/source.swift"
        rogue.parent.mkdir(parents=True)
        rogue.write_text("pass" + "key")
        self.check(False)

    def test_symlinked_applebind_xcframework_is_rejected(self):
        frameworks = self.root / "mobile/apple/Frameworks"
        frameworks.mkdir(parents=True)
        (frameworks / "Applebind.xcframework").symlink_to(
            self.root / "client", target_is_directory=True
        )
        self.check(False)

    def test_forbidden_names_and_environment_entries_are_rejected(self):
        for name in ("desktop/" + "pass" + "key.txt", "desktop/.env.example",
                     "desktop/.env-cache"):
            with self.subTest(name=name):
                path = self.root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("ok")
                self.check(False)
                path.unlink()
        for name in (".env-directory", ".env.xcframework"):
            directory = self.root / "desktop" / name
            directory.mkdir()
            self.check(False)
            directory.rmdir()

    def test_linked_framework_directory_cannot_hide_source(self):
        desktop = self.root / "desktop"
        desktop.mkdir()
        (desktop / "Linked.xcframework").symlink_to(self.root / "client",
                                                   target_is_directory=True)
        self.check(False)

    def test_matching_word_boundaries_and_exact_line_exceptions(self):
        path = self.root / "server/king/bot_astra.go"
        path.write_text("\n" * 202 + 'return nil, 0, fmt.Errorf("dupli' + 'cate %s", c)\n')
        self.check(True)
        path.write_text(path.read_text().replace("%s", "%v"))
        self.check(False)
        path.write_text("re" + "distribution is allowed")
        self.check(True)

    def test_apple_sources_are_scanned_for_markers(self):
        for name in ("mobile/applebind/bind.go", "mobile/apple/App/App.swift",
                     "mobile/apple/App/Info.plist", "mobile/apple/Project/project.pbxproj"):
            with self.subTest(name=name):
                path = self.root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(MARKER)
                self.check(False)
                path.unlink()

    def test_notarization_requires_accepted_status(self):
        check = Path(__file__).with_name("check-notary-result.py")
        for content, expected in (('{"status":"Accepted"}', 0),
                                  ('{"status":"Invalid"}', 1),
                                  ('{"status":"In Progress"}', 1),
                                  ('{}', 1), ('not-json', 1)):
            with self.subTest(content=content):
                result = subprocess.run([sys.executable, str(check)], input=content,
                                        capture_output=True, text=True)
                self.assertEqual(result.returncode, expected, result.stderr)

    def test_local_direct_packaging_uses_profile_and_stops_on_rejection(self):
        source = Path(__file__).parent
        scripts = self.root / ".github"
        scripts.mkdir()
        for name in ("package-macos-direct.sh", "check-notary-result.py", "check-developer-id.sh"):
            shutil.copy(source / name, scripts / name)
        (self.root / "desktop").mkdir()
        tools = self.root / "tools"
        tools.mkdir()
        stub = tools / "stub"
        stub.write_text('''#!/bin/bash
printf '%s\\n' "$(basename "$0") $*" >> "$CALL_LOG"
if [ "$(basename "$0")" = lipo ] && [ "$1" = -archs ]; then
  printf 'arm64 x86_64\\n'
fi
if [ "$(basename "$0")" = codesign ] && [ "$1" = --arch ]; then shift 2; fi
if [ "$(basename "$0")" = codesign ] && [ "$1" = -dvv ]; then
  if [ "$2" = "${BAD_SIGNATURE_PATH:-}" ]; then
    printf 'Authority=Developer ID Application: Paulo Laureano\\nTeamIdentifier=OTHER\\n' >&2
  else
    printf 'Authority=Developer ID Application: Paulo Laureano (6VSGV745RU)\\nTeamIdentifier=6VSGV745RU\\n' >&2
  fi
fi
if [ "$(basename "$0")" = cargo ] && [ "$2" = build ]; then
  mkdir -p target/universal-apple-darwin/release/bundle/{macos/Test.app/Contents/MacOS,dmg}
  cat > target/universal-apple-darwin/release/bundle/macos/Test.app/Contents/Info.plist <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>CFBundleExecutable</key><string>CardMaster Local</string></dict></plist>
PLIST
  touch "target/universal-apple-darwin/release/bundle/macos/Test.app/Contents/MacOS/CardMaster Local"
  touch target/universal-apple-darwin/release/bundle/dmg/Test.dmg
fi
if [ "$(basename "$0")" = xcrun ] && [ "$1" = notarytool ]; then
  printf '{"status":"%s"}\\n' "$NOTARY_STATUS"
fi
''')
        stub.chmod(0o755)
        for name in ("go", "lipo", "codesign", "cargo", "xcrun"):
            (tools / name).symlink_to(stub)
        env = os.environ | {"PATH": str(tools) + os.pathsep + os.environ["PATH"],
                            "APPLE_SIGNING_IDENTITY": "synthetic identity",
                            "NOTARY_PROFILE": "synthetic-profile",
                            "CALL_LOG": str(self.root / "calls"),
                            "NOTARY_STATUS": "Accepted"}
        script = scripts / "package-macos-direct.sh"
        no_profile = {key: value for key, value in env.items() if key != "NOTARY_PROFILE"}
        result = subprocess.run(["bash", str(script)], env=no_profile, capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.root / "calls").exists())
        result = subprocess.run(["bash", str(script)], env=env, capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        calls = (self.root / "calls").read_text()
        self.assertIn("codesign --force --sign synthetic identity --options runtime --timestamp", calls)
        self.assertIn("notarytool submit", calls)
        self.assertIn("--keychain-profile synthetic-profile", calls)
        self.assertIn("stapler staple", calls)
        self.assertIn("codesign -dvv desktop/binaries/locald-universal-apple-darwin", calls)
        self.assertIn("codesign -dvv target/universal-apple-darwin/release/bundle/macos/Test.app", calls)
        self.assertIn("codesign -dvv target/universal-apple-darwin/release/bundle/macos/Test.app/Contents/MacOS/locald", calls)
        (self.root / "calls").unlink()
        bad_app = "target/universal-apple-darwin/release/bundle/macos/Test.app"
        result = subprocess.run(["bash", str(script)], env=env | {"BAD_SIGNATURE_PATH": bad_app},
                                capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn("notarytool submit", (self.root / "calls").read_text())
        (self.root / "calls").unlink()
        result = subprocess.run(["bash", str(script)], env=env | {"NOTARY_STATUS": "Invalid"},
                                capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn("stapler staple", (self.root / "calls").read_text())

    def test_android_release_uses_signed_or_debug_artifacts_and_tests_binding(self):
        workflow = Path(__file__).with_name("workflows").joinpath("release.yml").read_text()
        build = Path(__file__).resolve().parents[1].joinpath("mobile/android/app/build.gradle.kts").read_text()
        for required in ("go test -race ./...", "mobile/androidbind", "app-release.apk",
                         "app-debug.apk", "refs/tags/", "apksigner", "CM_ANDROID_KEYSTORE_BASE64"):
            self.assertIn(required, workflow)
        self.assertNotIn("app-release-unsigned.apk android-artifacts", workflow)
        for required in ("CM_ANDROID_KEYSTORE_PATH", "CM_ANDROID_KEYSTORE_PASSWORD",
                         "CM_ANDROID_KEY_ALIAS", "CM_ANDROID_KEY_PASSWORD", "signingConfig"):
            self.assertIn(required, build)

    def test_rejects_unlisted_and_missing_server_entries(self):
        (self.root / "server" / "extra").mkdir()
        self.check(False)
        (self.root / "server" / "extra").rmdir()
        (self.root / "server" / "king").rmdir()
        self.check(False)

    def test_rejects_indented_dependency_directives(self):
        (self.root / "go.mod").write_text("module sample\n  require example.test/name v1.0.0\n")
        self.check(False)

    def test_mobile_module_may_have_dependencies(self):
        module = self.root / "mobile" / "androidbind" / "go.mod"
        module.parent.mkdir(parents=True)
        module.write_text("module sample/mobile\n\ngo 1.26.0\nrequire example.test/name v1.0.0\n")
        self.check(True)
        (self.root / "go.mod").write_text("module sample\nrequire example.test/name v1.0.0\n")
        self.check(False)

    def test_rejects_missing_required_client_file(self):
        (self.root / "client" / "icon.svg").unlink()
        self.check(False)

    def test_rejects_linked_roots(self):
        for name in ("client", "server"):
            with self.subTest(name=name):
                source = self.root / name
                saved = self.root / (name + "-saved")
                source.rename(saved)
                source.symlink_to(saved, target_is_directory=True)
                self.check(False)
                source.unlink()
                saved.rename(source)

    def test_rejects_test_files_and_fixture_directories(self):
        for name in ("test.mjs", "test-support.mjs", "run-suite-subset.mjs",
                     "nested/demo.test.mjs", "nested/test-demo.mjs", "nested/fixtures/example",
                     "test-bad.svg", "nested/demo.test.svg", "nested/demo.test.js.map"):
            with self.subTest(name=name):
                path = self.root / "client" / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("ok")
                self.check(False)
                path.unlink()
                if path.parent.name == "fixtures":
                    path.parent.rmdir()

    def test_rejects_excluded_names_and_directories(self):
        prefixes = ("on" + "line-", "ac" + "counts", "account" + "-panel",
                    "bot-key" + "-manager", "endgame" + "-share", "rat" + "ing",
                    "storage" + "-status", "local" + "-fixture")
        names = [("re" + "play") + ".mjs", "nested/mini-" + ("re" + "play") + ".json"]
        names += [prefix + "extra.mjs" for prefix in prefixes]
        names += [prefix + "dir/example.mjs" for prefix in prefixes]
        for name in names:
            with self.subTest(name=name):
                path = self.root / "client" / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("ok")
                try:
                    self.check(False)
                finally:
                    path.unlink()
                    if path.parent != self.root / "client":
                        path.parent.rmdir()

    def test_rejects_markers_in_either_surface(self):
        for name in ("index.html", "styles.css"):
            with self.subTest(name=name):
                path = self.root / "client" / name
                path.write_text(MARKER)
                self.check(False)
                path.write_text("ok")

    def test_rejects_markers_in_all_shipped_text(self):
        for name in ("client/shell.mjs", "server/king/engine.go", "locales/en.json",
                     "client/help.html", "client/nested.css", "client/diagram.svg"):
            with self.subTest(name=name):
                path = self.root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(MARKER)
                self.check(False)
                path.unlink()

    def test_mobile_sources_are_scanned_but_build_outputs_are_not(self):
        for name in ("mobile/androidbind/bind.go", "mobile/android/app/src/config.json",
                     "mobile/android/app/src/utility.py", "mobile/android/app/src/Screen.kt",
                     "mobile/android/build.gradle.kts", "mobile/android/app/src/layout.xml",
                     "mobile/android/gradle.properties"):
            with self.subTest(name=name):
                path = self.root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(MARKER)
                self.check(False)
                path.unlink()
        for name in ("mobile/android/.gradle/cache/source.go",
                     "mobile/android/build/generated.go",
                     "mobile/android/app/build/generated.go",
                     "mobile/android/.gradle/cache/script.kts",
                     "mobile/android/app/build/layout.xml"):
            with self.subTest(name=name):
                path = self.root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(MARKER)
                self.check(True)

    def test_mobile_links_cannot_hide_sources(self):
        mobile = self.root / "mobile"
        mobile.symlink_to(self.root / "client", target_is_directory=True)
        self.check(False)
        mobile.unlink()
        nested = mobile / "android" / "app" / "src"
        nested.mkdir(parents=True)
        (nested / "linked").symlink_to(self.root / "client", target_is_directory=True)
        self.check(False)

    def test_mobile_archives_are_not_scanned_as_text(self):
        for name in ("mobile/android/app/libs/local.aar",
                     "mobile/android/gradle/wrapper/gradle-wrapper.jar"):
            path = self.root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(MARKER)
        self.check(True)

    def test_android_text_extensions_are_scanned_outside_mobile(self):
        for suffix in (".kt", ".kts", ".xml", ".properties"):
            with self.subTest(suffix=suffix):
                path = self.root / "desktop" / ("source" + suffix)
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(MARKER)
                self.check(False)
                path.unlink()

    def test_apple_text_extensions_are_scanned_outside_mobile(self):
        for suffix in (".swift", ".plist", ".entitlements", ".pbxproj"):
            with self.subTest(suffix=suffix):
                path = self.root / "desktop" / ("source" + suffix)
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(MARKER)
                self.check(False)
                path.unlink()

    def test_workflow_yaml_markers_are_rejected(self):
        for suffix in (".yml", ".yaml"):
            with self.subTest(suffix=suffix):
                path = self.root / ".github" / "workflows" / ("test" + suffix)
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("run: echo " + MARKER)
                self.check(False)
                path.unlink()

    def test_apple_build_outputs_skipped_but_sibling_sources_scanned(self):
        for directory in ("mobile/apple/build", "mobile/apple/.build",
                          "mobile/apple/DerivedData",
                          "mobile/apple/Frameworks/Applebind.xcframework"):
            with self.subTest(directory=directory):
                generated = self.root / directory / "nested" / "generated.swift"
                generated.parent.mkdir(parents=True, exist_ok=True)
                generated.write_text(MARKER)
                self.check(True)
                sibling = self.root / (directory + "-extra") / "source.swift"
                sibling.parent.mkdir(parents=True, exist_ok=True)
                sibling.write_text(MARKER)
                self.check(False)
                sibling.unlink()

    def test_gitignore_skips_apple_build_outputs_not_sources(self):
        subprocess.run(["git", "init", "-q", str(self.root)], check=True)
        ignore = Path(__file__).resolve().parents[1] / ".gitignore"
        (self.root / ".gitignore").write_text(ignore.read_text())
        for path in ("mobile/apple/build/a.swift", "mobile/apple/.build/a.swift",
                     "mobile/apple/DerivedData/a.swift", "desktop/Lib.xcframework/a.swift"):
            with self.subTest(path=path):
                result = subprocess.run(["git", "check-ignore", "-q", path], cwd=self.root)
                self.assertEqual(result.returncode, 0)
        for path in ("mobile/apple/Sources/a.swift", "mobile/apple/build-extra/a.swift"):
            with self.subTest(path=path):
                result = subprocess.run(["git", "check-ignore", "-q", path], cwd=self.root)
                self.assertEqual(result.returncode, 1)


if __name__ == "__main__":
    unittest.main()
