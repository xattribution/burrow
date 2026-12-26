module burrow/desktop

go 1.27.5

require (
	burrow v0.0.0-00010101000000-000000000000
	github.com/wailsapp/wails/v3 v3.2.0
	golang.org/x/sys v0.50.0
)

replace burrow => ..

require (
	github.com/coder/websocket v1.8.15 // indirect
	github.com/ebitengine/purego v0.11.3 // indirect
	github.com/go-ole/go-ole v1.3.0 // indirect
	github.com/godbus/dbus/v5 v5.2.2 // indirect
	golang.org/x/crypto v0.59.0 // indirect
	golang.org/x/net v0.62.0 // indirect
	golang.org/x/term v0.48.0 // indirect
)
