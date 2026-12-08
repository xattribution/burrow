package main

// Problem reports from paired phones: a crash, a freeze (an ANR, with the threads'
// stacks) or a native crash, sent the next time the app runs. They are kept in the
// state folder, the newest 100 per device, and summed up in the log.

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	reportMaxBytes = 512 << 10
	reportsKept    = 100
)

var reportNameRe = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

func (a *App) apiDeviceReport(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name    string `json:"name"`
		Text    string `json:"text"`
		Version string `json:"version"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, reportMaxBytes+(64<<10))
	if err := readJSON(r, &in); err != nil || strings.TrimSpace(in.Text) == "" {
		httpErr(w, 400, "bad request")
		return
	}
	ai := authOf(r)
	var device string
	_ = a.st.db.QueryRow(`SELECT name FROM devices WHERE id=?`, ai.deviceID).Scan(&device)
	dir := filepath.Join(a.cfg.StateDir, "reports", reportNameRe.ReplaceAllString(ai.deviceID, "-"))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		httpErr(w, 500, "could not keep the report")
		return
	}
	name := strings.Trim(reportNameRe.ReplaceAllString(in.Name, "-"), "-")
	if name == "" {
		name = "report"
	}
	file := filepath.Join(dir, time.Now().UTC().Format("20060102-150405")+"-"+trunc(name, 60)+".txt")
	text := fmt.Sprintf("device: %s\nuser: %s\napp: %s\nreceived: %s\n\n%s", device, ai.user.Name, trunc(in.Version, 40), time.Now().UTC().Format(time.RFC3339), trunc(in.Text, reportMaxBytes))
	if err := os.WriteFile(file, []byte(text), 0o640); err != nil {
		httpErr(w, 500, "could not keep the report")
		return
	}
	pruneReports(dir)
	log.Printf("device report from %q (%s): %s\n%s", device, trunc(in.Version, 40), filepath.Base(file), indent(firstLines(in.Text, 12)))
	writeJSON(w, map[string]bool{"ok": true})
}

func pruneReports(dir string) {
	des, _ := os.ReadDir(dir)
	var names []string
	for _, d := range des {
		if !d.IsDir() {
			names = append(names, d.Name())
		}
	}
	sort.Strings(names) // timestamped: oldest first
	for len(names) > reportsKept {
		_ = os.Remove(filepath.Join(dir, names[0]))
		names = names[1:]
	}
}

func firstLines(s string, n int) string {
	lines := strings.SplitN(s, "\n", n+1)
	if len(lines) > n {
		lines = append(lines[:n], "...")
	}
	return strings.Join(lines, "\n")
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n    ")
}
