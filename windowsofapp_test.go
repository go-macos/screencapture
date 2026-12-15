// Copyright (c) the go-macos/screencapture authors.
// SPDX-License-Identifier: BSD-3-Clause

package screencapture

import "testing"

// A synthetic Content: no window server needed, so this runs on every platform.
func syntheticApps() *Content {
	return &Content{Windows: []Window{
		{ID: 1, AppName: "Safari", BundleID: "com.apple.Safari", Layer: 0, OnScreen: false, Frame: Rect{W: 2000, H: 1500}},
		{ID: 2, AppName: "Safari", BundleID: "com.apple.Safari", Layer: 0, OnScreen: true, Frame: Rect{W: 800, H: 600}},
		{ID: 3, AppName: "Safari", BundleID: "com.apple.Safari", Layer: 0, OnScreen: true, Frame: Rect{W: 1200, H: 900}},
		{ID: 4, AppName: "Safari", BundleID: "com.apple.Safari", Layer: 25, OnScreen: true, Frame: Rect{W: 3000, H: 30}},
		{ID: 5, AppName: "Safari Technology Preview", BundleID: "com.apple.SafariTechnologyPreview", Layer: 0, OnScreen: true, Frame: Rect{W: 100, H: 100}},
		{ID: 6, AppName: "Finder", BundleID: "com.apple.finder", Layer: 0, OnScreen: true, Frame: Rect{W: 500, H: 500}},
	}}
}

func ids(ws []Window) []uint32 {
	var out []uint32
	for _, w := range ws {
		out = append(out, w.ID)
	}
	return out
}

func equalIDs(a, b []uint32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// A zero-area window can never be captured, so it must not outrank a real one.
func TestWindowsOfAppZeroAreaIsNotMain(t *testing.T) {
	c := &Content{Windows: []Window{
		{ID: 1, AppName: "X", Layer: 0, OnScreen: true},
		{ID: 2, AppName: "X", Layer: 0, OnScreen: false, Frame: Rect{W: 50, H: 50}},
	}}
	if got := ids(c.WindowsOfApp("X")); !equalIDs(got, []uint32{2, 1}) {
		t.Errorf("order = %v, want [2 1]", got)
	}
}

// Equal windows keep the order the system listed them in.
func TestWindowsOfAppTiesKeepListOrder(t *testing.T) {
	r := Rect{W: 10, H: 10}
	c := &Content{Windows: []Window{
		{ID: 5, AppName: "X", OnScreen: true, Frame: r},
		{ID: 4, AppName: "X", OnScreen: true, Frame: r},
	}}
	if got := ids(c.WindowsOfApp("X")); !equalIDs(got, []uint32{5, 4}) {
		t.Errorf("order = %v, want [5 4]", got)
	}
}

func TestWindowsOfApp(t *testing.T) {
	c := syntheticApps()
	// Main window first: layer 0 + on screen + largest (3, then 2); then the
	// off-screen one (1), then the layer-25 strip (4) -- main-eligible beats
	// area, area orders the rest.
	want := []uint32{3, 2, 1, 4}
	for _, q := range []string{"com.apple.Safari", "Safari", "safari", "SAFARI"} {
		if got := ids(c.WindowsOfApp(q)); !equalIDs(got, want) {
			t.Errorf("WindowsOfApp(%q) = %v, want %v", q, got, want)
		}
	}
}

func TestWindowsOfAppExactness(t *testing.T) {
	c := syntheticApps()
	// The bundle ID is an EXACT match: neither a prefix nor another case.
	for _, q := range []string{"com.apple.safari", "com.apple", "Saf", "", "nothing"} {
		if got := c.WindowsOfApp(q); len(got) != 0 {
			t.Errorf("WindowsOfApp(%q) = %v, want none", q, ids(got))
		}
	}
	// A name with spaces matches only that application.
	if got := ids(c.WindowsOfApp("safari technology preview")); !equalIDs(got, []uint32{5}) {
		t.Errorf("got %v, want [5]", got)
	}
	// Input order is not mutated.
	if c.Windows[0].ID != 1 {
		t.Error("WindowsOfApp reordered the Content's own windows")
	}
}

// An empty query must not match a window whose bundle ID or name is itself
// empty: without the guard, "" == "" would select every unnamed window.
func TestWindowsOfAppEmptyQueryMatchesNothing(t *testing.T) {
	c := &Content{Windows: []Window{{ID: 1}, {ID: 2, AppName: "x"}}}
	if got := c.WindowsOfApp(""); got != nil {
		t.Errorf("WindowsOfApp(\"\") = %v, want nil", ids(got))
	}
}
