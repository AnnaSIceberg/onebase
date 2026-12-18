package ui

import "testing"

func TestPlaybackSeconds(t *testing.T) {
	for _, c := range [][4]int64{{0, 0, 0, 0}, {499, 499, 0, 0}, {500, 100, 1, 1}, {800, 800, 1, 1}, {3800, 3800, 4, 3}, {4200, 4200, 4, 4}, {3000, 151, 3, 1}, {3000, 2150, 3, 2}, {3000, 3000, 3, 3}} {
		d, p := playbackSeconds(c[0], c[1])
		if d != c[2] || p != c[3] {
			t.Errorf("%v: %d %d", c, d, p)
		}
	}
}
