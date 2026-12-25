# Netspline for iPhone, iPad and Mac

One SwiftUI code base in Apple's own controls. iOS 26, iPadOS 26 and macOS 26 or newer, because the system draws Liquid Glass from there on.

| | |
|---|---|
| `NetsplineKit/` | The calls of the app (the same that `web/app` makes) as Swift functions. `Netspline` is what screens use. Below it is a `Wire`: `Inside` or `Program` |
| `App/` | The screens and the model. `Engine.swift` is the only file that knows which of the two it is |
| `Netspline.xcodeproj` | The targets **Netspline** (iPhone and iPad, `com.netspline.app`), **Netspline Mac** (`com.netspline.desktop`) and **UITests**. New files in `App/` belong to it by themselves |
| `../lib.go` | The program as a library, only in builds with the tag `applib` |

**iPhone and iPad** have the program inside the app (`Inside`). A call goes straight to the handler, without a port that other apps could reach and that would die whenever the system suspends the app.

**The Mac** has it as a process of its own next to the app (`Program`), with the folders and the drive in Finder, as the app before had.

## Building

Needs Xcode 27, and Go in the PATH.

```
apple/build-go.sh          # the library for iPhone, simulator and tests, and the Mac's program
xcodebuild -project apple/Netspline.xcodeproj -scheme Netspline -destination 'generic/platform=iOS Simulator' build
xcodebuild -project apple/Netspline.xcodeproj -scheme 'Netspline Mac' -destination 'generic/platform=macOS' build
```

Add `NETSPLINE_SERVER=https://connect.example.com` for the server the iPhone app signs in to by itself. Without it the first screen asks for one.

```
apple/test.sh                       # NetsplineKit against a real server on this Mac, both ways
apple/simulator.sh "iPhone 18 Pro"  # the app itself: sign in, be approved, open, send, be suspended and come back
go test -tags applib -run TestLib . # the library alone, on any system
```

`simulator.sh` leaves a picture of each step in `apple/build/pictures-of-tests`. It puts the certificate of its test server on that simulator, and nothing on the Mac.

## What iOS doesn't allow, and what is done instead

- **Nothing runs while the app is suspended.** The phone isn't reachable for other devices then, and is shown as off to them. That is why it shares no folders. Coming back, `wake` looks for every connection afresh, and calls wait up to eight seconds for that, so a tap in the first second doesn't say that a device is off.
- **A transfer stops with the app.** It gets the half minute the system gives, then waits and goes on from the same piece when the app is back, also after it was ended. Uploads by the system itself (background `URLSession`) don't fit: they send a finished file to a web address, while ours are sealed piece by piece with keys that change with each session. For long uploads a person starts there is `BGContinuedProcessingTask`, for photos at night `BGProcessingTask`. Neither is built yet, and the system decides when the second one runs.
- **No direct connection from outside the home.** `burrow-tether` is a program of its own, and iOS starts none. At home the phone reaches devices directly, elsewhere through Netspline Connect. The way there is the library of tethersys, as Android has it.
- **No push.** Without Apple's push service nobody can wake the app to ask for an approval. Notifications come only while it runs.
- **A backup doesn't bring the account along.** The device's key is in the Keychain for this device only. A new iPhone signs in and is approved like any other.
