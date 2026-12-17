package ui

import "testing"

func TestPlaybackSeconds(t *testing.T) {
	for _, c := range [][4]int64{{0, 0, 0, 0}, {800, 500, 0, 0}, {3000, 151, 3, 1}, {3000, 2150, 3, 2}, {3000, 3000, 3, 3}} {
		d, p := playbackSeconds(c[0], c[1])
		if d != c[2] || p != c[3] {
			t.Errorf("%v: %d %d", c, d, p)
		}
	}
}
