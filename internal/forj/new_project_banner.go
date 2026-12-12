package forj

import (
	"bytes"
	"compress/zlib"
	_ "embed"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"goforj.dev/version"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
	"golang.org/x/term"
)

const (
	bannerFrames  = 88
	bannerRows    = 12
	bannerCols    = 23
	bannerCells   = bannerRows * bannerCols
	bannerTagline = "Build incredible applications"
)

// Each frame stores one shade and one Braille dot mask per cell, XORed
// with the previous frame before compression. See scripts/new-project-banner.py.
//
//go:embed new_project_banner.bin
var bannerArtwork []byte

type projectBanner struct {
	data    []byte
	label   string
	height  int
	frame   int
	light   bool
	started time.Time
}

type bannerTick struct{}

// newProjectBanner keeps the animation exclusive to an interactive terminal.
func newProjectBanner() projectBanner {
	fd := int(os.Stdout.Fd())
	w, h, err := term.GetSize(fd)
	if err != nil || !term.IsTerminal(int(os.Stdin.Fd())) || !bannerColorsEnabled() || os.Getenv("TERM") == "dumb" {
		return projectBanner{}
	}
	b := projectBanner{label: bannerVersion(version.Version, version.Commit)}
	b.resize(w, h)
	return b
}

// bannerVersion keeps local module pseudo-versions short enough for the label.
func bannerVersion(v, commit string) string {
	v = strings.TrimSuffix(v, "+dirty")
	if semver.IsValid("v"+strings.TrimPrefix(v, "v")) && !module.IsPseudoVersion(v) && len(v) <= len(bannerTagline) {
		return v
	}
	if commit == "" || commit == "none" {
		return "dev"
	}
	return "dev · " + commit[:min(7, len(commit))]
}

// resize reserves room for the prompt and never restarts playback after a resize.
func (b *projectBanner) resize(width, height int) {
	if b.label == "" {
		return
	}
	b.height = height
	if width < 3+bannerCols+1+len(bannerTagline) || height < 23 {
		b.frame = bannerFrames - 1
		b.height = 0
		return
	}
	if b.data == nil {
		b.data = decodeBanner(bannerArtwork)
		b.started = time.Now()
	}
}

// decodeBanner restores the artwork once per wizard. A damaged asset must
// leave the project prompt usable.
func decodeBanner(data []byte) []byte {
	r, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	defer r.Close()
	const size = 2 * bannerCells * bannerFrames
	frames, err := io.ReadAll(io.LimitReader(r, size+1))
	if err != nil || len(frames) != size {
		return nil
	}
	for i := 2 * bannerCells; i < size; i++ {
		frames[i] ^= frames[i-2*bannerCells]
	}
	return frames
}

// playing keeps the timer active until the turn finishes, the prompt advances or the banner no longer fits.
func (b projectBanner) playing() bool {
	return b.data != nil && b.frame < bannerFrames-1
}

// tick schedules against the original start so redraw time does not extend the turn.
func (b projectBanner) tick() tea.Cmd {
	if !b.playing() {
		return nil
	}
	progress := float64(b.frame+1) / (bannerFrames - 1)
	due := time.Duration(float64(3*time.Second) * (1 - math.Sqrt(1-progress)))
	return tea.Tick(due-time.Since(b.started), func(time.Time) tea.Msg { return bannerTick{} })
}

// view keeps the banner in Bubble Tea's redraw region so typing and animation
// never compete for the terminal cursor.
func (b projectBanner) view(promptRows int) string {
	if b.data == nil || b.height < bannerRows+4+promptRows+1 {
		return ""
	}
	shades := [8]int{161, 180, 198, 214, 226, 238, 247, 255}
	tagline, versionColor := "207;207;213", "165;164;174"
	if b.light {
		shades = [8]int{121, 103, 85, 69, 58, 48, 39, 32}
		tagline, versionColor = "65;65;72", "94;90;100"
	}
	frame := b.data[b.frame*2*bannerCells:]
	var out strings.Builder
	out.WriteString("\n\n")
	for y := range bannerRows {
		out.WriteString("   ")
		last := -1
		for i := y * bannerCols; i < (y+1)*bannerCols; i++ {
			dots := frame[bannerCells+i]
			if dots == 0 {
				out.WriteByte(' ')
				continue
			}
			gray := shades[frame[i]&7]
			if gray != last {
				fmt.Fprintf(&out, "\x1b[38;2;%d;%d;%dm", gray, gray, gray)
				last = gray
			}
			out.WriteRune(0x2800 + rune(dots))
		}
		out.WriteString("\x1b[0m")
		switch y {
		case 4:
			out.WriteString(" \x1b[1mGoForj\x1b[0m")
		case 5:
			fmt.Fprintf(&out, " \x1b[38;2;%sm%s\x1b[0m", tagline, bannerTagline)
		case 7:
			fmt.Fprintf(&out, " \x1b[38;2;%sm%s\x1b[0m", versionColor, b.label)
		}
		out.WriteByte('\n')
	}
	out.WriteString("\n\n")
	return out.String()
}
