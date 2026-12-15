// Copyright (c) the go-macos/screencapture authors.
// SPDX-License-Identifier: BSD-3-Clause

// Command sccheck reports what github.com/go-macos/screencapture can see and
// capture on this machine, and is the quickest way to find out whether the
// Screen Recording permission is in place.
//
//	sccheck                          # permission, displays, window count
//	sccheck -windows                 # the full window list
//	sccheck -request                 # ask the system for the permission
//	sccheck -display 1 -n 30 -o ~/Library/Application\ Support/shots/d.png
//	sccheck -window 1234 -n 30 -o ~/Library/Application\ Support/shots/w.png
//	sccheck -app Safari -out ~/Library/Application\ Support/shots/s.png   # main window of an app, by name or bundle ID
//
// A capture run reports the frames it actually received, the rate it achieved
// and the milliseconds per frame, and writes the last frame to a PNG.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/go-appdirs/outdir"
	"github.com/go-macos/screencapture"
)

// osExit is a seam so run's exit paths stay testable.
var osExit = os.Exit

func main() { osExit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// run is the whole command. It returns the process exit status: 0 for success,
// 1 for a failure, 2 for a usage error.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sccheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		listWindows = fs.Bool("windows", false, "list every capturable window")
		request     = fs.Bool("request", false, "ask the system for the Screen Recording permission")
		displayID   = fs.Uint("display", 0, "capture this CGDirectDisplayID (0 = the main display)")
		windowID    = fs.Uint("window", 0, "capture this CGWindowID instead of a display")
		own         = fs.Bool("own", false, "enumerate only this process's own content (needs no permission)")
		frames      = fs.Int("n", 0, "capture this many frames, then stop")
		app         = fs.String("app", "", "capture the main window of this application (name or bundle ID), one frame, to a PNG")
		out         = fs.String("o", "", "write the last captured frame to this PNG")
		width       = fs.Int("w", 0, "capture width in pixels (0 = native)")
		height      = fs.Int("h", 0, "capture height in pixels (0 = native)")
		fps         = fs.Float64("fps", 60, "frame-rate ceiling")
		cursor      = fs.Bool("cursor", false, "draw the mouse pointer into the capture")
		timeout     = fs.Duration("timeout", 30*time.Second, "give up after this long")
	)
	fs.StringVar(out, "out", "", "same as -o")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	if !available() {
		fmt.Fprintln(stderr, "ScreenCaptureKit is not available on this system")
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	if *request {
		fmt.Fprintf(stdout, "requesting Screen Recording permission…\n")
		granted := screencapture.RequestAuthorization()
		fmt.Fprintf(stdout, "granted: %v\n", granted)
		if !granted {
			fmt.Fprintf(stderr, "\n%v\n", screencapture.ErrPermissionDenied)
			fmt.Fprintln(stderr, "\nNote: once an application has been refused, the system records the")
			fmt.Fprintln(stderr, "refusal and shows NO further prompt. Only System Settings can change it.")
			return 1
		}
		return 0
	}

	fmt.Fprintf(stdout, "ScreenCaptureKit: available\n")
	fmt.Fprintf(stdout, "Screen Recording permission: %v\n", screencapture.Authorized())

	if *app != "" {
		return captureApp(ctx, stdout, stderr, *app, *out,
			screencapture.Options{Width: *width, Height: *height, FPS: *fps, ShowsCursor: *cursor})
	}
	if *frames > 0 {
		return capture(ctx, stdout, stderr, *displayID, *windowID, *own, *frames, *out,
			screencapture.Options{
				Width: *width, Height: *height, FPS: *fps, ShowsCursor: *cursor,
			})
	}

	content, err := enumerate(ctx, *own)
	if err != nil {
		fmt.Fprintf(stderr, "\n%v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "\n%d display(s):\n", len(content.Displays))
	for _, d := range content.Displays {
		main := ""
		if d.Main {
			main = "  [main]"
		}
		fmt.Fprintf(stdout, "  %s  scale %g%s\n", d, d.Scale(), main)
	}
	fmt.Fprintf(stdout, "\n%d window(s), %d application(s)\n",
		len(content.Windows), len(content.Applications))
	if *listWindows {
		for _, w := range content.Windows {
			onscreen := ""
			if w.OnScreen {
				onscreen = " on-screen"
			}
			fmt.Fprintf(stdout, "  %s layer %d%s\n", w, w.Layer, onscreen)
		}
	} else if len(content.Windows) > 0 {
		fmt.Fprintln(stdout, "  (pass -windows for the list)")
	}
	return 0
}

// enumerate picks the permissioned or the permission-free listing.
func enumerate(ctx context.Context, own bool) (*screencapture.Content, error) {
	if own {
		return screencapture.CurrentProcessShareable(ctx)
	}
	return screencapture.Shareable(ctx)
}

// capture opens a stream, pulls n frames, reports the rate and writes a PNG.
func capture(ctx context.Context, stdout, stderr io.Writer, displayID, windowID uint,
	own bool, n int, out string, opt screencapture.Options) int {
	content, err := enumerate(ctx, own || windowID != 0)
	if err != nil && windowID != 0 {
		// A window of our own is capturable without a grant; fall back.
		content, err = screencapture.CurrentProcessShareable(ctx)
	}
	if err != nil {
		fmt.Fprintf(stderr, "\n%v\n", err)
		return 1
	}

	var s *screencapture.Stream
	var what string
	if windowID != 0 {
		w, werr := content.Window(uint32(windowID))
		if werr != nil {
			fmt.Fprintf(stderr, "\n%v\n", werr)
			return 1
		}
		what = w.String()
		s, err = screencapture.CaptureWindow(ctx, w, opt)
	} else {
		var d screencapture.Display
		if displayID == 0 {
			d, err = content.MainDisplay()
		} else {
			d, err = content.Display(uint32(displayID))
		}
		if err != nil {
			fmt.Fprintf(stderr, "\n%v\n", err)
			return 1
		}
		what = d.String()
		s, err = screencapture.CaptureDisplay(ctx, d, opt)
	}
	if err != nil {
		fmt.Fprintf(stderr, "\n%v\n", err)
		return 1
	}
	defer s.Close()

	fmt.Fprintf(stdout, "\ncapturing %s at %dx%d, ceiling %g fps\n",
		what, s.Options().Width, s.Options().Height, s.Options().FPS)

	var last screencapture.Frame
	got := 0
	start := time.Now()
	for got < n {
		f, err := s.WaitFrame(ctx)
		if err != nil {
			if errors.Is(err, screencapture.ErrNoFrame) && got > 0 {
				// Not a failure: nothing on the captured surface moved.
				break
			}
			fmt.Fprintf(stderr, "\nframe %d: %v\n", got, err)
			return 1
		}
		last = f
		got++
	}
	elapsed := time.Since(start)
	st := s.Stats()
	fmt.Fprintf(stdout, "%d frames in %v = %.1f fps (%.3f ms per frame)\n",
		got, elapsed.Round(time.Millisecond), float64(got)/elapsed.Seconds(),
		float64(elapsed.Microseconds())/float64(max(got, 1))/1000)
	fmt.Fprintf(stdout, "delivered=%d idle=%d superseded=%d\n", st.Frames, st.Idle, st.Superseded)
	if !last.Valid() {
		fmt.Fprintln(stderr, "no valid frame was captured")
		return 1
	}
	fmt.Fprintf(stdout, "last frame: %dx%d stride=%d (Width*4=%d, %d bytes of row padding)\n",
		last.Width, last.Height, last.Stride, last.Width*4, last.Stride-last.Width*4)

	if out == "" {
		return 0
	}
	return saveFrame(stdout, stderr, last.NRGBA, out, "capture")
}

// Seams: the whole -app path is exercised in tests without a window server.
var (
	available  = screencapture.Available
	shareable  = screencapture.Shareable
	openStream = func(ctx context.Context, w screencapture.Window, opt screencapture.Options) (frameStream, error) {
		// On error the *Stream is nil and captureApp never touches it.
		return screencapture.CaptureWindow(ctx, w, opt)
	}
)

// frameStream is the part of *screencapture.Stream that captureApp uses.
type frameStream interface {
	WaitFrame(ctx context.Context) (screencapture.Frame, error)
	Close() error
}

// saveFrame resolves out (checked, see resolveOut) and writes the frame there.
func saveFrame(stdout, stderr io.Writer, frame func() (*image.NRGBA, error), out, name string) int {
	path, err := resolveOut(out, name)
	if err != nil {
		fmt.Fprintf(stderr, "\n%v\n", err)
		return 1
	}
	return writeImage(stdout, stderr, frame, path)
}

// captureSpec says where a capture may go: durable, and never in a work tree.
func captureSpec(dir string) outdir.Spec {
	return outdir.Spec{
		App:  "go-macos-screencapture",
		Env:  "SCREENCAPTURE_ARTIFACT_DIR",
		Sub:  "captures",
		Want: dir,
	}
}

// resolveOut returns the PNG path to write: out when given, otherwise a file
// named after the application in the default capture directory. Either way the
// directory is checked, and refused if it lies inside a git work tree (a
// capture is a picture of the user's screen and must never be committable).
func resolveOut(out, name string) (string, error) {
	if out == "" {
		dir, err := outdir.Ensure(captureSpec(""))
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, sanitize(name)+".png"), nil
	}
	dir, err := outdir.Ensure(captureSpec(filepath.Dir(out)))
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, filepath.Base(out))
	// os.Create follows a symlink at the leaf, which could point into a work
	// tree the directory check never saw.
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("refusing to write through the symlink %s", path)
	}
	return path, nil
}

// sanitize keeps an application name usable as a file name.
func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			return r
		}
		return '_'
	}, s)
}

// writeImage encodes the frame to a PNG at out, an already-resolved path.
func writeImage(stdout, stderr io.Writer, frame func() (*image.NRGBA, error), out string) int {
	img, err := frame()
	if err != nil {
		fmt.Fprintf(stderr, "\n%v\n", err)
		return 1
	}
	f, err := os.Create(out)
	if err != nil {
		fmt.Fprintf(stderr, "\n%v\n", err)
		return 1
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		fmt.Fprintf(stderr, "\n%v\n", err)
		return 1
	}
	if err := f.Close(); err != nil {
		fmt.Fprintf(stderr, "\n%v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "wrote %s (%dx%d)\n", out, img.Bounds().Dx(), img.Bounds().Dy())
	return 0
}

// printable replaces control characters, so an application name cannot inject
// terminal escape sequences into the candidate list.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, s)
}

// appCandidates lists the applications that own a window, as "name (bundle)",
// sorted, so a failed lookup tells the user what they could have typed.
func appCandidates(c *screencapture.Content) []string {
	seen := map[string]bool{}
	var out []string
	for _, w := range c.Windows {
		s := fmt.Sprintf("%s (%s)", printable(w.AppName), printable(w.BundleID))
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// captureApp captures one frame of the main window of the named application
// (ScreenCaptureKit captures a window even when others cover it), and writes
// it to a PNG. It only reads: the application is never focused or raised.
func captureApp(ctx context.Context, stdout, stderr io.Writer, app, out string, opt screencapture.Options) int {
	content, err := shareable(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "\n%v\n", err)
		return 1
	}
	ws := content.WindowsOfApp(app)
	if len(ws) == 0 {
		fmt.Fprintf(stderr, "\nno window belongs to an application named or identified %q.\napplications with windows:\n", app)
		for _, c := range appCandidates(content) {
			fmt.Fprintf(stderr, "  %s\n", c)
		}
		return 1
	}
	// Resolved after the lookup so an unknown application leaves no directory.
	path, err := resolveOut(out, app)
	if err != nil {
		fmt.Fprintf(stderr, "\n%v\n", err)
		return 1
	}
	w := ws[0]
	fmt.Fprintf(stdout, "\ncapturing %s (%d window(s) for %q)\n", w, len(ws), app)
	s, err := openStream(ctx, w, opt)
	if err != nil {
		fmt.Fprintf(stderr, "\n%v\n", err)
		return 1
	}
	defer s.Close()
	f, err := s.WaitFrame(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "\nno frame: %v\n", err)
		return 1
	}
	if !f.Valid() {
		fmt.Fprintln(stderr, "no valid frame was captured")
		return 1
	}
	return writeImage(stdout, stderr, f.NRGBA, path)
}
