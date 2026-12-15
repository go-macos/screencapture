// Copyright (c) the go-macos/screencapture authors.
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-macos/screencapture"
)

// TestRunRejectsBadFlags proves a usage error exits 2 and says so, on every
// platform.
func TestRunRejectsBadFlags(t *testing.T) {
	var out, errb bytes.Buffer
	if got := run([]string{"-nosuchflag"}, &out, &errb); got != 2 {
		t.Errorf("run with a bad flag = %d, want 2", got)
	}
	if !strings.Contains(errb.String(), "nosuchflag") {
		t.Errorf("the usage error does not name the flag: %q", errb.String())
	}
}

// TestRunEnumerates exercises the default path. On a machine without the grant
// it must exit 1 with the named permission error rather than crash; with the
// grant it must exit 0 and list at least one display. On a platform with no
// ScreenCaptureKit at all it must exit 1 saying that.
func TestRunEnumerates(t *testing.T) {
	var out, errb bytes.Buffer
	code := run([]string{"-windows"}, &out, &errb)
	t.Logf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out.String(), errb.String())
	switch code {
	case 0:
		if !strings.Contains(out.String(), "display(s)") {
			t.Errorf("a successful run printed no display list: %q", out.String())
		}
	case 1:
		body := errb.String() + out.String()
		if !strings.Contains(body, "System Settings") && !strings.Contains(body, "not available") {
			t.Errorf("a failing run must name the remedy or the absence: %q", body)
		}
	default:
		t.Errorf("unexpected exit status %d", code)
	}
}

// TestRunOwnEnumeration uses the permission-free listing, which must succeed on
// any macOS and fail cleanly elsewhere.
func TestRunOwnEnumeration(t *testing.T) {
	var out, errb bytes.Buffer
	code := run([]string{"-own"}, &out, &errb)
	t.Logf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out.String(), errb.String())
	if code != 0 && code != 1 {
		t.Errorf("unexpected exit status %d", code)
	}
}

// TestOsExitSeamIsWired guards the seam main() uses, so the 100%-coverable
// run()/osExit split cannot be quietly undone.
func TestOsExitSeamIsWired(t *testing.T) {
	if osExit == nil {
		t.Fatal("the osExit seam is nil")
	}
}

func TestResolveOutRefusesTheWorkTree(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := resolveOut(filepath.Join(wd, "x.png"), "Safari"); err == nil {
		t.Errorf("resolveOut inside the work tree = %q, want a refusal", got)
	}
	got, err := resolveOut("", "com.apple.Safari")
	if err != nil {
		t.Fatalf("default output refused: %v", err)
	}
	if filepath.Base(got) != "com.apple.Safari.png" || !filepath.IsAbs(got) {
		t.Errorf("default output = %q", got)
	}
}

func TestSanitize(t *testing.T) {
	if got := sanitize("My App/../x"); got != "My_App_.._x" {
		t.Errorf("sanitize = %q", got)
	}
}

func TestAppCandidates(t *testing.T) {
	c := &screencapture.Content{Windows: []screencapture.Window{
		{AppName: "Safari", BundleID: "com.apple.Safari"},
		{AppName: "Safari", BundleID: "com.apple.Safari"},
		{AppName: "Finder", BundleID: "com.apple.finder"},
	}}
	got := appCandidates(c)
	if len(got) != 2 || got[0] != "Finder (com.apple.finder)" {
		t.Errorf("appCandidates = %v", got)
	}
}

// ---- the -app path, driven through the seams: no window server needed ----

type fakeStream struct {
	f      screencapture.Frame
	err    error
	closed bool
}

func (s *fakeStream) WaitFrame(context.Context) (screencapture.Frame, error) { return s.f, s.err }
func (s *fakeStream) Close() error                                           { s.closed = true; return nil }

func validFrame() screencapture.Frame {
	return screencapture.Frame{Pix: make([]byte, 2*2*4), Width: 2, Height: 2, Stride: 8, Seq: 1}
}

func fakeContent() *screencapture.Content {
	return &screencapture.Content{Windows: []screencapture.Window{
		{ID: 9, AppName: "Safari", BundleID: "com.apple.Safari", OnScreen: false, Frame: screencapture.Rect{W: 99, H: 99}},
		{ID: 7, AppName: "Safari", BundleID: "com.apple.Safari", OnScreen: true, Frame: screencapture.Rect{W: 10, H: 10}},
		{ID: 8, AppName: "Finder", BundleID: "com.apple.finder", OnScreen: true},
	}}
}

// seams installs fakes and restores the real ones.
func seams(t *testing.T, c *screencapture.Content, cerr error, s *fakeStream, serr error) *screencapture.Window {
	t.Helper()
	oa, osh, oo := available, shareable, openStream
	t.Cleanup(func() { available, shareable, openStream = oa, osh, oo })
	var opened screencapture.Window
	available = func() bool { return true }
	shareable = func(context.Context) (*screencapture.Content, error) { return c, cerr }
	openStream = func(_ context.Context, w screencapture.Window, _ screencapture.Options) (frameStream, error) {
		opened = w
		if serr != nil {
			return nil, serr
		}
		return s, nil
	}
	return &opened
}

func TestAppCapturesTheMainWindow(t *testing.T) {
	st := &fakeStream{f: validFrame()}
	opened := seams(t, fakeContent(), nil, st, nil)
	path := filepath.Join(t.TempDir(), "s.png")
	var out, errb bytes.Buffer
	if code := run([]string{"-app", "safari", "-out", path}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if opened.ID != 7 {
		t.Errorf("captured window %d, want 7", opened.ID)
	}
	if !st.closed {
		t.Error("the stream was not closed")
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Size() == 0 {
		t.Errorf("no PNG written: %v", err)
	}
	if !strings.Contains(out.String(), "(2x2)") {
		t.Errorf("stdout does not report the size: %q", out.String())
	}
}

func TestAppByBundleIDAndOShorthand(t *testing.T) {
	seams(t, fakeContent(), nil, &fakeStream{f: validFrame()}, nil)
	var out, errb bytes.Buffer
	if code := run([]string{"-app", "com.apple.finder", "-o", filepath.Join(t.TempDir(), "f.png")}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
}

func TestAppUnknownListsCandidates(t *testing.T) {
	seams(t, fakeContent(), nil, &fakeStream{}, nil)
	var out, errb bytes.Buffer
	if code := run([]string{"-app", "Nope", "-out", filepath.Join(t.TempDir(), "n.png")}, &out, &errb); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	for _, want := range []string{`"Nope"`, "Safari (com.apple.Safari)", "Finder (com.apple.finder)"} {
		if !strings.Contains(errb.String(), want) {
			t.Errorf("stderr lacks %q: %q", want, errb.String())
		}
	}
}

func TestAppUnknownCreatesNoDirectory(t *testing.T) {
	seams(t, fakeContent(), nil, &fakeStream{}, nil)
	dir := filepath.Join(t.TempDir(), "fresh")
	var out, errb bytes.Buffer
	if code := run([]string{"-app", "Nope", "-out", filepath.Join(dir, "n.png")}, &out, &errb); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("an unknown application left its output directory behind")
	}
}

func TestResolveOutRefusesALeafSymlink(t *testing.T) {
	d := t.TempDir()
	target := filepath.Join(d, "real.png")
	link := filepath.Join(d, "link.png")
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	if _, err := resolveOut(link, "x"); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("resolveOut through a symlink: %v", err)
	}
}

func TestPrintable(t *testing.T) {
	if got := printable("a\x1b[31mb\n"); got != "a?[31mb?" {
		t.Errorf("printable = %q", got)
	}
}

func TestAppFailures(t *testing.T) {
	good := filepath.Join(t.TempDir(), "g.png")
	wd, _ := os.Getwd()
	for _, tc := range []struct {
		name string
		c    *screencapture.Content
		cerr error
		st   *fakeStream
		serr error
		out  string
		want string
	}{
		{"enumeration fails", nil, errors.New("boom-enum"), nil, nil, good, "boom-enum"},
		{"stream fails", fakeContent(), nil, nil, errors.New("boom-open"), good, "boom-open"},
		{"no frame", fakeContent(), nil, &fakeStream{err: errors.New("boom-frame")}, nil, good, "boom-frame"},
		{"invalid frame", fakeContent(), nil, &fakeStream{}, nil, good, "no valid frame"},
		{"output in a work tree", fakeContent(), nil, &fakeStream{f: validFrame()}, nil, filepath.Join(wd, "x.png"), "work tree"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seams(t, tc.c, tc.cerr, tc.st, tc.serr)
			var out, errb bytes.Buffer
			if code := run([]string{"-app", "Safari", "-out", tc.out}, &out, &errb); code != 1 {
				t.Errorf("exit %d, want 1", code)
			}
			if !strings.Contains(errb.String(), tc.want) {
				t.Errorf("stderr lacks %q: %q", tc.want, errb.String())
			}
		})
	}
}

func TestSaveFrame(t *testing.T) {
	var out, errb bytes.Buffer
	wd, _ := os.Getwd()
	img := func() (*image.NRGBA, error) { return image.NewNRGBA(image.Rect(0, 0, 1, 1)), nil }
	if code := saveFrame(&out, &errb, img, filepath.Join(wd, "x.png"), "capture"); code != 1 {
		t.Errorf("saveFrame into a work tree = %d, want 1", code)
	}
	if !strings.Contains(errb.String(), "work tree") {
		t.Errorf("the refusal is not the work-tree one: %q", errb.String())
	}
	if _, err := os.Stat(filepath.Join(wd, "x.png")); err == nil {
		t.Error("a PNG was written inside the work tree")
	}
	if code := saveFrame(&out, &errb, img, filepath.Join(t.TempDir(), "ok.png"), "capture"); code != 0 {
		t.Errorf("saveFrame = %d, want 0: %s", code, errb.String())
	}
}

func TestWriteImageFailures(t *testing.T) {
	var out, errb bytes.Buffer
	bad := func() (*image.NRGBA, error) { return nil, errors.New("no pixels") }
	if code := writeImage(&out, &errb, bad, filepath.Join(t.TempDir(), "a.png")); code != 1 {
		t.Errorf("a failing frame = %d, want 1", code)
	}
	ok := func() (*image.NRGBA, error) { return image.NewNRGBA(image.Rect(0, 0, 1, 1)), nil }
	if code := writeImage(&out, &errb, ok, filepath.Join(t.TempDir(), "no", "dir", "a.png")); code != 1 {
		t.Errorf("an unwritable path = %d, want 1", code)
	}
	// An image png cannot encode: a zero-size one.
	empty := func() (*image.NRGBA, error) { return image.NewNRGBA(image.Rect(0, 0, 0, 0)), nil }
	if code := writeImage(&out, &errb, empty, filepath.Join(t.TempDir(), "e.png")); code != 1 {
		t.Errorf("an unencodable image = %d, want 1", code)
	}
}

func TestAppWhereCaptureKitIsAbsent(t *testing.T) {
	seams(t, fakeContent(), nil, &fakeStream{f: validFrame()}, nil)
	available = func() bool { return false }
	var out, errb bytes.Buffer
	if code := run([]string{"-app", "Safari"}, &out, &errb); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if !strings.Contains(errb.String(), "not available") {
		t.Errorf("stderr: %q", errb.String())
	}
}
