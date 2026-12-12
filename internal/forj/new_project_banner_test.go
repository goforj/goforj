package forj

import (
	"bytes"
	"compress/zlib"
	"image/color"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// TestBannerVersion keeps release labels distinct from local build identities.
func TestBannerVersion(t *testing.T) {
	for _, tc := range []struct{ v, commit, want string }{
		{"v0.47.10", "dc3afd16f", "v0.47.10"},
		{"0.48.0-beta.1", "none", "0.48.0-beta.1"},
		{"v0.47.11-0.20261212081912-dc3afd16f123+dirty", "dc3afd16f", "dev · dc3afd1"},
		{"(devel)", "none", "dev"},
		{"dev", "", "dev"},
		{"devel", "abcd", "dev · abcd"},
		{"v1.0.0-" + strings.Repeat("x", 30), "none", "dev"},
	} {
		if got := bannerVersion(tc.v, tc.commit); got != tc.want {
			t.Errorf("bannerVersion(%q, %q) = %q, want %q", tc.v, tc.commit, got, tc.want)
		}
	}
}

// TestDecodeBanner rejects malformed artwork without blocking the first prompt.
func TestDecodeBanner(t *testing.T) {
	var short bytes.Buffer
	w := zlib.NewWriter(&short)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{nil, short.Bytes(), bannerArtwork[:len(bannerArtwork)-1]} {
		if decodeBanner(data) != nil {
			t.Fatal("accepted invalid banner data")
		}
	}
}

// TestProjectBannerPlayback verifies that the turn ends on the original mark and keeps the prompt stationary.
func TestProjectBannerPlayback(t *testing.T) {
	m := initialModel()
	m.banner.label = "v0.47.10"
	m.banner.resize(80, 24)
	if !m.banner.playing() || m.Init() == nil {
		t.Fatal("expected animated wizard")
	}
	first := m.View().Content
	for _, text := range []string{"GoForj", bannerTagline, "v0.47.10", "Project Name"} {
		if !strings.Contains(first, text) {
			t.Fatalf("missing %q", text)
		}
	}
	for i := 1; i < bannerFrames; i++ {
		next, cmd := m.Update(bannerTick{})
		m = next.(model)
		if m.banner.frame != i || (cmd != nil) != (i < bannerFrames-1) {
			t.Fatalf("unexpected timer at frame %d", i)
		}
		view := m.View().Content
		if strings.Count(view, "\n") != strings.Count(first, "\n") {
			t.Fatalf("prompt moved at frame %d", i)
		}
		if i == bannerFrames/2 && view == first {
			t.Fatal("logo never moved")
		}
	}
	if m.View().Content != first {
		t.Fatal("turn did not settle on the starting mark")
	}
}

// TestProjectBannerInput ensures the first keystroke goes to the project name.
func TestProjectBannerInput(t *testing.T) {
	m := initialModel()
	m.banner.label = "dev"
	m.banner.resize(90, 32)
	next, _ := m.Update(tea.BackgroundColorMsg{Color: color.White})
	m = next.(model)
	if !strings.Contains(m.View().Content, "38;2;65;65;72m") {
		t.Fatal("expected dark lettering on a light background")
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
	next, cmd := next.Update(bannerTick{})
	m = next.(model)
	if cmd != nil || m.banner.playing() || m.projectInput.Value() != "a" {
		t.Fatal("input lost or playback resumed")
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if strings.Contains(next.View().Content, bannerTagline) || !strings.Contains(next.View().Content, "Go Module Path") {
		t.Fatal("banner should yield to the next field")
	}
}

// TestProjectBannerSize guards against reflow over the wizard on narrow or short terminals.
func TestProjectBannerSize(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{{Width: 55, Height: 32}, {Width: 80, Height: 22}} {
		m := initialModel()
		m.banner.label = "dev"
		m.banner.resize(80, 24)
		next, _ := m.Update(size)
		if next.(model).banner.playing() || strings.Contains(next.View().Content, bannerTagline) {
			t.Fatal("banner did not fit")
		}
		next, _ = next.Update(tea.WindowSizeMsg{Width: 56, Height: 24})
		b := next.(model).banner
		if b.playing() || !strings.Contains(next.View().Content, bannerTagline) || b.view(9) != "" {
			t.Fatal("expected a static banner only when the full prompt fits")
		}
	}
	var disabled projectBanner
	disabled.resize(100, 50)
	if disabled.view(6) != "" || disabled.tick() != nil {
		t.Fatal("resize enabled a disabled banner")
	}
}
