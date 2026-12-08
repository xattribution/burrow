package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A paired phone's crash report is kept in the state folder, the newest 100 per device.
func TestDeviceReports(t *testing.T) {
	e := setup(t)
	d := pairedDevice(t, e, "Phone")
	send := func(name, text string) int {
		b, _ := json.Marshal(map[string]string{"name": name, "text": text, "version": "1.3.0"})
		return d.do("POST", "/api/device/report", map[string]string{"Content-Type": "application/json"}, b).status
	}
	if s := send("crash ../../etc", "java.lang.IllegalStateException: boom\n\tat x.y(Z.kt:1)"); s != 200 {
		t.Fatalf("report: %d", s)
	}
	if s := send("empty", "  "); s != 400 {
		t.Fatalf("empty report: %d", s)
	}
	root := filepath.Join(e.app.cfg.StateDir, "reports")
	devs, _ := os.ReadDir(root)
	if len(devs) != 1 {
		t.Fatalf("report folders: %v", devs)
	}
	dir := filepath.Join(root, devs[0].Name())
	files, _ := os.ReadDir(dir)
	if len(files) != 1 || strings.Contains(files[0].Name(), "..") || strings.Contains(files[0].Name(), "/") {
		t.Fatalf("report files: %v", files)
	}
	b, _ := os.ReadFile(filepath.Join(dir, files[0].Name()))
	if !strings.Contains(string(b), "device: Phone") || !strings.Contains(string(b), "IllegalStateException: boom") {
		t.Fatalf("report text: %s", b)
	}
	for i := range 105 {
		_ = os.WriteFile(filepath.Join(dir, "20000101-0000"+strings.Repeat("0", 2)+"-"+string(rune('a'+i%26))+string(rune('a'+i/26))+".txt"), nil, 0o640)
	}
	send("again", "more")
	if files, _ = os.ReadDir(dir); len(files) != reportsKept {
		t.Fatalf("kept %d reports", len(files))
	}
}
