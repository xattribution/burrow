# Build Netspline from the source

| Folder | What it is |
|---|---|
| the root | The server, in Go, which also runs inside the apps |
| `web/app` | The screens of the app in the browser and on the desktop |
| `android` | The Android app, in Kotlin |
| `apple` | The app for iPhone, iPad and Mac, in Swift ([README](../apple/README.md)) |
| `desktop` | The window and the installers for Windows and Linux |
| `cmd/burrow-connect` | A server that connects devices and has no files ([README](../deploy/connect/README.md)) |
| `tether` | A helper in Rust that reaches phones without an open port |
| `internal/help` | The manual ([how to write for it](../internal/help/README.md)) |

Netspline was first called Burrow, and some commands and settings in the code still have that name.

## The server

You need the Go version in `go.mod`. The web pages have no build step of their own.

```bash
go test ./...
mkdir -p testdata state drop
BURROW_DATA=./testdata BURROW_STATE=./state BURROW_DROP=./drop go run .
```

Open `https://localhost:47823` and use the setup key from the output. To build the image, run `docker build -t netspline .`

The tests of the web pages run in a real browser and need Node and Playwright. Run `node web/app/test/_test.mjs` for the pages alone, or `node web/app/test/_real.mjs` to test them with the real program behind them.

## Try several devices on one computer

First start a Connect server that lets anyone on this computer sign in without a password:

```bash
BURROW_CONNECT_DEV=1 BURROW_CONNECT_DATA=./connect-data go run ./cmd/burrow-connect
```

In a second terminal, start the app, which opens in your browser:

```bash
BURROW_CONNECT_URL=http://127.0.0.1:47834 go run . app --open
```

In a third terminal, you can start a second device with its own keys:

```bash
BURROW_CONNECT_URL=http://127.0.0.1:47834 BURROW_STATE=/tmp/netspline-two BURROW_ADDR=:47923 go run . app --open
```

## The Android app

You need the Android SDK. The tests start the Go server, connect to it and draw every screen.

```bash
cd android
./gradlew :shared:jvmTest :app:testNetsplineDebugUnitTest
./gradlew :app:assembleNetsplineDebug
```

## The desktop app

On Linux, install `fuse3`, `libgtk-4-dev` and `libwebkitgtk-6.0-dev`. These commands then make a `.deb`:

```bash
mkdir -p dist/linux
CGO_ENABLED=0 go build -tags nowiki -o dist/linux/netspline-node .
(cd desktop && go build -tags production -o ../dist/linux/netspline-desktop .)
desktop/package/linux.sh 0.1.4 dist/linux
```

For Windows and Mac, use `windows.sh` and `mac.sh` in `desktop/package`. The `connect` workflow shows each step.

## The helper for phones

This helper connects phones to the server without an open port. You need Rust to build it, and the tests that use it are skipped if you don't.

```bash
(cd tether && cargo build --release)
BURROW_TEST_TETHER_BIN=$PWD/tether/target/release/burrow-tether go test ./...
ANDROID_NDK_HOME=/path/to/ndk android/tether/build.sh   # the library in the Android app
```

## The pictures on the front page

`docs/pictures/make.mjs` takes the screenshots, using the example household from the tests. The drawing is an SVG file you can edit by hand, in a light and a dark version.

## Releases

`deploy/netspline-image` names the image that people install. [CI.md](CI.md) describes what runs on GitHub and on which machines.
