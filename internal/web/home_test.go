package web

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestHomeContentsMatchesVisibleSections(t *testing.T) {
	_, h := closingSetup(t)
	code, body, _ := get(t, h, "/")
	if code != http.StatusOK {
		t.Fatalf("home: %d", code)
	}
	ids := func(pattern string) []string {
		var result []string
		for _, match := range regexp.MustCompile(pattern).FindAllStringSubmatch(body, -1) {
			result = append(result, match[1])
		}
		return result
	}
	links := ids(`href="#home-([a-z]+)"`)
	sections := ids(`<section [^>]+id="home-([a-z]+)"`)
	want := []string{"review", "closing", "ongoing", "done"}
	if !slices.Equal(links, want) || !slices.Equal(links, sections) {
		t.Errorf("contents links %v, sections %v, want both %v", links, sections, want)
	}
	if !strings.Contains(body, `href="#home-closing" aria-label="完了確認待ち 1件"><span class="nav-emoji" aria-hidden="true">✅</span><span class="home-contents-title">完了確認待ち</span><span class="count">1</span>`) {
		t.Error("the closing link does not have a decorative emoji and the same count as the section")
	}
}
