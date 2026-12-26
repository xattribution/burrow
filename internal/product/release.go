package product

// The published apps that a server offers for download. BURROW_CONNECT_DOWNLOADS_FILE
// replaces them. A new release changes this file and nothing else.
const (
	Version  = "0.1.1"
	releases = "https://github.com/xattribution/netspline/releases/download/" + ID + "-v" + Version + "/"
)

type App struct{ Platform, URL, Size, SHA256 string }

// Apps has one entry per platform; without a URL there is nothing to download yet.
var Apps = []App{
	{"windows", releases + Name + "-Setup.exe", "9 MB", "31db330683c0536b7dee90299308e91e43a1774afbe17f9ad77cb9234689e56d"},
	{"mac", releases + Name + ".dmg", "26 MB", "eb8c75ed5c96d05aeff4fdcfbb4c9929ec2995f5712dfe559667ff654a47166b"},
	{"linux", "", "", ""},
	{"android", releases + Name + "-android-test.apk", "108 MB", "4c1b52ffde18939ed23ef8dc6ed78fa2b24b1b78b01a9ade7fa86e9e00cea56e"},
}
