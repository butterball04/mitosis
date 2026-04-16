package main

import (
	"fmt"
	"io"
	"strings"
)

// bannerArt is the ANSI-shadow block-letter rendering of "MITOSIS".
// Kept as a raw string so the Unicode box-drawing characters stay
// intact without escape juggling.
const bannerArt = `
███╗   ███╗ ██╗ ████████╗  ██████╗  ███████╗ ██╗ ███████╗
████╗ ████║ ██║ ╚══██╔══╝ ██╔═══██╗ ██╔════╝ ██║ ██╔════╝
██╔████╔██║ ██║    ██║    ██║   ██║ ███████╗ ██║ ███████╗
██║╚██╔╝██║ ██║    ██║    ██║   ██║ ╚════██║ ██║ ╚════██║
██║ ╚═╝ ██║ ██║    ██║    ╚██████╔╝ ███████║ ██║ ███████║
╚═╝     ╚═╝ ╚═╝    ╚═╝     ╚═════╝  ╚══════╝ ╚═╝ ╚══════╝
`

const (
	bannerWidth   = 58
	bannerBrand   = "trymitosis.com"
	bannerTagline = "fast and isolated database branches for agents"
)

// PrintBanner writes the block-letter wordmark plus version, URL, and
// tagline to w. When useColor is true the metadata lines are dimmed so
// the wordmark stays the focal point.
func PrintBanner(w io.Writer, useColor bool) {
	dim, reset := "", ""
	if useColor {
		dim = "\x1b[2m"
		reset = "\x1b[0m"
	}
	fmt.Fprint(w, bannerArt)
	meta := fmt.Sprintf("v%s · %s", version, bannerBrand)
	fmt.Fprintln(w, centerLine(meta, bannerWidth, dim, reset))
	fmt.Fprintln(w, centerLine(bannerTagline, bannerWidth, dim, reset))
	fmt.Fprintln(w)
}

// centerLine left-pads s so it sits approximately centered inside a
// line of the given width, then wraps it with prefix/suffix (typically
// ANSI dim + reset).
func centerLine(s string, width int, prefix, suffix string) string {
	pad := (width - len(s)) / 2
	if pad < 0 {
		pad = 0
	}
	return strings.Repeat(" ", pad) + prefix + s + suffix
}
