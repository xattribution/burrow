# Building it

| Folder | What it is |
|---|---|
| the root | The server, in Go. The same program does the work inside the apps |
| `web/app` | The app in the browser and on the desktop |
| `android` | The Android app, in Kotlin |
| `apple` | The app for iPhone, iPad and Mac, in Swift: [its README](../apple/README.md) |
| `desktop` | The window and the installers for Windows and Linux |
| `cmd/burrow-connect` | A server that connects devices and has no files: [its README](../deploy/connect/README.md) |
| `tether` | A helper in Rust that reaches phones without an open port |
| `internal/help` | The manual: [for writers](../internal/help/README.md) |

The program was first called Burrow. Commands and settings in the code still have that name in places.

## The server

Needs the Go version in `go.mod`. There is no build step for the pages.

```bash
go test ./...
mkdir -p testdata state drop
BURROW_DATA=./testdata BURROW_STATE=./state BURROW_DROP=./drop go run .
```

It opens at `https://localhost:47823`, and the setup key is in the output. The image: `docker build -t netspline .`

The pages have tests that run in a real browser. They need Node and Playwright: `node web/app/test/_test.mjs`, and `node web/app/test/_real.mjs` with the real program behind it.

## Everything on one computer

A server that lets anyone on this computer sign in without a password, for trying things out:

```bash
BURROW_CONNECT_DEV=1 BURROW_CONNECT_DATA=./connect-data go run ./cmd/burrow-connect
```

In a second terminal, the app. It opens in your browser:

```bash
BURROW_CONNECT_URL=http://127.0.0.1:47834 go run . app --open
```

And a second "device" with keys of its own:

```bash
BURROW_CONNECT_URL=http://127.0.0.1:47834 BURROW_STATE=/tmp/netspline-two BURROW_ADDR=:47923 go run . app --open
```

## The Android app

Needs the Android SDK. The tests start the Go server and talk to it, and draw every screen.

```bash
cd android
./gradlew :shared:jvmTest :app:testNetsplineDebugUnitTest
./gradlew :app:assembleNetsplineDebug
```

## The desktop app

For Linux, with `fuse3`, `libgtk-4-dev` and `libwebkitgtk-6.0-dev` installed. It makes a `.deb`:

```bash
mkdir -p dist/linux
CGO_ENABLED=0 go build -tags nowiki -o dist/linux/netspline-node .
(cd desktop && go build -tags production -o ../dist/linux/netspline-desktop .)
desktop/package/linux.sh 0.1.4 dist/linux
```

`desktop/package/windows.sh` and `mac.sh` make the others. The `connect` workflow shows each step.

## The helper for phones

Needs Rust. Tests that use it are skipped without it.

```bash
(cd tether && cargo build --release)
BURROW_TEST_TETHER_BIN=$PWD/tether/target/release/burrow-tether go test ./...
ANDROID_NDK_HOME=/path/to/ndk android/tether/build.sh   # the library in the Android app
```

## The pictures on the front page

`docs/pictures/make.mjs` takes them from the example household in the tests. The two drawings are plain SVG.

## Releases

[CI.md](CI.md) says what runs where. The image people get is the one named in `deploy/netspline-image`.
