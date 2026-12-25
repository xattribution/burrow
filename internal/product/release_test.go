package product

import (
	"regexp"
	"strings"
	"testing"
)

func TestAppsAreWholeOrAbsent(t *testing.T) {
	for _, a := range Apps {
		if a.URL == "" {
			if a.Size != "" || a.SHA256 != "" {
				t.Errorf("%s has details but no download", a.Platform)
			}
			continue
		}
		if !strings.HasPrefix(a.URL, "https://") || !strings.Contains(a.URL, Version) || a.Size == "" || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(a.SHA256) {
			t.Errorf("%s: %+v", a.Platform, a)
		}
	}
}
