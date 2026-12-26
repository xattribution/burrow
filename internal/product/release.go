package product

// The published apps that a server offers for download. BURROW_CONNECT_DOWNLOADS_FILE
// replaces them. A new release changes this file and nothing else.
const (
	Version  = "0.1.4"
	releases = "https://github.com/xattribution/netspline/releases/download/" + ID + "-v" + Version + "/"
)

type App struct{ Platform, URL, Size, SHA256 string }

// Apps has one entry per platform; without a URL there is nothing to download yet.
var Apps = []App{
	{"windows", releases + Name + "-Setup.exe", "21 MB", "adae4abede05cfddbac0d9a6c6a510457f35e7e39ffa80602a0f13d9765d4c84"},
	{"mac", releases + Name + ".dmg", "50 MB, macOS 26 or later", "c4b280ff41217fb6a3e6f5cb386c4f8bb3ea81d4431e2adc2faf16d5bfe4008f"},
	{"linux", "", "", ""},
	{"android", releases + Name + ".apk", "15 MB", "6aada7ded924e53b3d96dad64403607561ccb3a06ec5ca992bc23f6e3ca66603"},
}
