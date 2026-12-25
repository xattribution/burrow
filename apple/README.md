# Netspline for iPhone, iPad and Mac

One SwiftUI code base in Apple's own controls. iOS 26, iPadOS 26 and macOS 26 or newer, because the system draws Liquid Glass from there on.

| | |
|---|---|
| `NetsplineKit/` | The calls of the app (the same that `web/app` makes) as Swift functions. `Netspline` is what screens use. Below it is a `Wire`: `Inside` or `Program` |
| `App/` | The screens and the model. `Engine.swift` is the only file that knows which of the two it is. `Desk.swift` is what one window shows and where it can go. `Memory.swift` keeps what was seen for the next start and for times without a connection. `Phone/` is only for iPhone and iPad: photo backup, time in the background, Quick Look and the player. `Mac/` is only for the Mac: the window with its sidebar, table, icons and preview, menus, settings, first start, menu bar item, drag and drop |
| `Share/`, `Handover/` | Netspline in the share sheet of other apps, and what it and the app leave for each other |
| `Netspline.xcodeproj` | The targets **Netspline** (iPhone and iPad, `com.netspline.app`), **Netspline Share** (`com.netspline.app.share`, inside it), **Netspline Mac** (`com.netspline.desktop`) and **UITests**. New files in these folders belong to them by themselves |
| `../lib.go` | The program as a library, only in builds with the tag `applib` |

**iPhone and iPad** have the program inside the app (`Inside`). A call goes straight to the handler, without a port that other apps could reach and that would die whenever the system suspends the app.

Which way leads to a device, over the home network, Tailscale, another VPN or the server, is the program's business on both (`ways.go`). `Moves` hears from the system when the network changes and tells it, so it needn't look every two seconds and also notices another network with the same address.

**The Mac** has it as a process of its own next to the app (`Program`), with the folders and the drive in Finder, as the app before had.

On the Mac a double click opens the file itself where there is one: in a folder of this Mac, or in the drive when it is on. Otherwise it only shows a copy in Quick Look, because a change made to a copy would be lost.

## Building

Needs Xcode 27, and Go in the PATH.

```
apple/build-go.sh          # the library for iPhone, simulator and tests, and the Mac's program
xcodebuild -project apple/Netspline.xcodeproj -scheme Netspline -destination 'generic/platform=iOS Simulator' build
xcodebuild -project apple/Netspline.xcodeproj -scheme 'Netspline Mac' -destination 'generic/platform=macOS' build
```

Add `NETSPLINE_SERVER=https://connect.example.com` for the server the iPhone app signs in to by itself. Without it the first screen asks for one.

On a server someone chose, signing in and **Add this device** on its page is all: that is five taps with the one the system asks, and an address to type. `test1SignIn` counts them, and fails when anything else is asked. On the build's own server another device types six digits, which `digitsOnTheAppsOwnServer` tries.

```
apple/test.sh                       # NetsplineKit against a real server on this Mac, both ways
apple/simulator.sh "iPhone 18 Pro"  # the app itself: sign in, open, send, be suspended and come back, a link for certain people
go test -tags applib -run TestLib . # the library alone, on any system
```

`linkForTwoPeople` and `nobodyElseGetsIn` try the doors: a stranger with a link that is for two others, a browser that was left signed in, an answer meant for another device, another person of the same server, and a device that was taken off the list. `mail.py` is the mail server for the codes people get.

`simulator.sh` leaves a picture of each step in `apple/build/pictures-of-tests`. It puts the certificate of its test server on that simulator, and nothing on the Mac.

To look at the screens rather than test them:

```
apple/tour.sh "iPhone 18 Pro" light dark large solid   # a picture of every screen, in build/tour
apple/tour.sh "iPhone Duo" folded open
apple/more.sh "iPhone 18 Pro" photos share approve "iPad Pro 11-inch (M5)"
```

`tour.sh "iPhone 18 Pro" many audit away` runs `LookTests`: a folder with 5000 files and how long it takes, the system's own check of contrast and type, and the app with devices that stop answering and a start without them. `knock.sh` is a Mac that asks to join, for the pictures of that.

The pictures in the folders are the system's own, made once in `build/pictures`. `tour.sh` starts its own server with links, visits and two AIs on it (`test-server.sh scene`) and signs in once for each simulator. `more.sh` tests photo backup, sharing from the Photos app and approving the Mac of `knock.sh`, which signs in as an earlier version did.

For the Mac, also over SSH with nobody signed in at its screen:

```
apple/mac-tour.sh       # a picture of every screen in build/mac-tour, and a check of keys, moving, copying, undo and the drive
apple/mac-update.py /Applications/Netspline.app dist/mac/Netspline.app build/burrow-connect   # an update keeps sign-in, folders and drive
```

Both give the app a home folder of its own in `build`; only its settings are kept by macOS elsewhere, and the first deletes its own. The views draw themselves there, so glass is missing in the pictures, text on it is black in the dark, and the line chosen in the sidebar is painted by the tour. `mac-tour.sh` needs Go 1.27, because only its programs trust the certificate of the test server. `Netspline --menus` of a debug build prints the menus with their keys.

`desktop/package/mac.sh` makes the disk image from this app, signed and notarized when it is told how.

What each app does with the interfaces Apple wants reasons for is in `App/PrivacyInfo.xcprivacy` and `Share/PrivacyInfo.xcprivacy`. Without them an upload is refused.

Before the first build for a real iPhone, `com.netspline.app`, `com.netspline.app.share` and the App Group `group.com.netspline.app` have to be registered at Apple. Without the group the share sheet says that nobody is signed in.

## What iOS doesn't allow, and what is done instead

- **Nothing runs while the app is suspended.** The phone isn't reachable for other devices then, and is shown as off to them. That is why it shares no folders. Coming back, `wake` looks for every connection afresh, and calls wait up to eight seconds for that, so a tap in the first second doesn't say that a device is off.
- **A transfer stops with the app, unless the system gives it time.** What a person sends asks for that (`BGContinuedProcessingTask`): the system shows the progress and a way to stop it. If it says no, there is half a minute. Then the transfer waits and goes on from the same piece when the app is back, also after it was ended. Uploads by the system itself (background `URLSession`) don't fit: they send a finished file to a web address, while ours are sealed piece by piece with keys that change with each session.
- **Photos are backed up while the app is open, and when the system lets it** (`BGProcessingTask`), often at night while charging. Simulators run no background tasks, so this has to be tried on a real iPhone.
- **The share sheet can't send by itself.** The program runs once, in the app. The share extension puts the files in the App Group's folder with the folder they are for, and leaves a notification that opens the app, which sends them. The system also lets the app do it in its own time.
- **No direct connection from outside the home.** `burrow-tether` is a program of its own, and iOS starts none. At home and in a VPN the phone reaches devices directly, elsewhere through the server. The way there is the library of tethersys, as Android has it.
- **No push.** Without Apple's push service nobody can wake the app to ask for an approval. Notifications come while it runs and when the system lets it look for news, at most every quarter of an hour and often much later.
- **A backup doesn't bring the account along.** The device's key is in the Keychain for this device only. A new iPhone signs in like any other device.
