package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestPrintBanner_IncludesWordmarkAndMetadata(t *testing.T) {
	var buf bytes.Buffer
	PrintBanner(&buf, false)

	out := buf.String()

	// The top of the wordmark is a characteristic marker — if the art
	// drifts or gets mangled, this line is the first thing to break.
	if !strings.Contains(out, "███╗   ███╗ ██╗ ████████╗") {
		t.Errorf("banner missing ANSI-shadow wordmark top line:\n%s", out)
	}

	if !strings.Contains(out, "trymitosis.com") {
		t.Errorf("banner missing brand URL:\n%s", out)
	}

	if !strings.Contains(out, bannerTagline) {
		t.Errorf("banner missing tagline %q:\n%s", bannerTagline, out)
	}

	// The version is injected via -ldflags at release time. Locally it
	// defaults to "dev", so just assert the leading "v" appears.
	if !strings.Contains(out, "v"+version) {
		t.Errorf("banner missing version %q:\n%s", version, out)
	}
}

func TestPrintBanner_NoColorOmitsAnsiEscapes(t *testing.T) {
	var buf bytes.Buffer
	PrintBanner(&buf, false)

	if strings.Contains(buf.String(), "\x1b[") {
		t.Errorf("useColor=false banner must not contain ANSI escapes, got:\n%s", buf.String())
	}
}

func TestPrintBanner_ColorEmitsDimAndReset(t *testing.T) {
	var buf bytes.Buffer
	PrintBanner(&buf, true)

	out := buf.String()
	if !strings.Contains(out, "\x1b[2m") {
		t.Errorf("useColor=true banner must contain dim escape, got:\n%s", out)
	}
	if !strings.Contains(out, "\x1b[0m") {
		t.Errorf("useColor=true banner must contain reset escape, got:\n%s", out)
	}
}

func TestCenterLine_Symmetric(t *testing.T) {
	got := centerLine("abc", 9, "", "")
	// width 9, len 3, pad = 3 → "   abc"
	want := "   abc"
	if got != want {
		t.Errorf("centerLine(%q, 9) = %q, want %q", "abc", got, want)
	}
}

func TestCenterLine_ClampsNegativePad(t *testing.T) {
	long := "this string is longer than the width"
	got := centerLine(long, 10, "", "")
	if got != long {
		t.Errorf("centerLine must not truncate; got %q, want %q", got, long)
	}
}
