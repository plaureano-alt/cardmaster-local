# CardMaster Local for Apple platforms

Build the ignored framework before opening the project:

```sh
cd mobile/applebind
gomobile bind -tags apple_urlsession -target=ios,iossimulator,macos -iosversion=18.0 -macosversion=13.0 -o ../apple/Frameworks/Applebind.xcframework .
```

The version flags are important: without the macOS flag, the native objects
can inherit the installed SDK version instead of the app's deployment floor.
The framework is statically linked; it is not embedded as a dynamic framework.
Open `CardMasterLocal.xcodeproj` and choose the iOS or macOS scheme.
