# CardMaster Local

Open-source, local-first trick-taking card games — **King**, **Sueca**, and **Bridge** — for Desktop (macOS, Linux, Windows), Android / Android TV, iOS / iPadOS, and Mac App Store.

Play completely offline against built-in AI bots, host instant local Wi-Fi / hotspot tables via QR code for nearby phones and browsers (no extra app install or login required), or optionally tap **Play Online** to connect to [CardMaster Online](https://cardmaster.plaureano.com/).

## Features

- **Three classic games:**
  - **King** — ten-hand cycle with six penalty contracts and four auctioned declarations.
  - **Sueca** — traditional 40-card Portuguese partnership trick-taking.
  - **Bridge** — full bidding, mirrored dummy play, claims, and scoring.
- **Zero accounts or tracking locally:** runs an embedded Go engine (`localengine`) on loopback / local Wi-Fi with built-in AI bots.
- **LAN & TV Table mode:** host a room on one screen and let nearby friends join from any browser via the on-screen QR code.

## Building from source

### Local CLI server
```sh
go run ./cmd/locald
```

### Desktop (Tauri)
Requires Go 1.26+ and Rust:
```sh
go build -o desktop/binaries/locald ./cmd/locald
cd desktop && cargo tauri dev
```

### Android / Android TV
Requires Go 1.26+, `gomobile`, JDK 21, and Android SDK/NDK:
```sh
cd mobile/androidbind
CGO_LDFLAGS="-Wl,-z,max-page-size=16384" gomobile bind -target=android/arm64,android/amd64 -androidapi 24 -o ../android/app/libs/localengine.aar .
cd ../android && ./gradlew assembleDebug
```

### Apple (iOS / iPadOS / macOS)
Requires Go 1.26+, `gomobile`, and Xcode:
```sh
cd mobile/applebind
gomobile bind -target=ios,iossimulator,macos -tags apple_urlsession -iosversion=18.0 -macosversion=13.0 -o ../apple/Frameworks/Applebind.xcframework .
```
Then open `mobile/apple/CardMasterLocal.xcodeproj` and select `CardMasterLocal-iOS` or `CardMasterLocal-macOS`.

## License

Released under the Clear BSD License — see [LICENSE](LICENSE).
Card art provenance is documented in [client/assets/cards/ATTRIBUTION.md](client/assets/cards/ATTRIBUTION.md).
