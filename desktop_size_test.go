package main

import "testing"

func TestDesktopSizeFitsWorkArea(t *testing.T) {
	for _, test := range []struct{ w, h, wantW, wantH int }{
		{1920, 1040, 1180, 760},
		{1280, 680, 1180, 608},
		{1024, 600, 976, 528},
		{800, 480, 752, 408},
		{640, 360, 592, 288},
		{0, 0, 1180, 760},
	} {
		w, h := desktopSize(test.w, test.h)
		if w != test.wantW || h != test.wantH {
			t.Errorf("work area %dx%d: got %dx%d, want %dx%d", test.w, test.h, w, h, test.wantW, test.wantH)
		}
	}
}
