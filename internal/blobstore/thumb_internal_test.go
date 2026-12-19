package blobstore

import "testing"

func TestThumbSide(t *testing.T) {
	for _, c := range []struct{ w, h, want int }{
		{2048, 1536, 683}, // 4:3
		{1536, 2048, 683}, // portrait
		{2048, 1152, 911}, // 16:9
		{2048, 512, 1024}, // panorama: longer side capped
		{2048, 2048, 512}, // square
		{640, 480, 0},     // already about thumbnail size
		{1024, 600, 0},    // short side within 5/4 and long side within the cap
		{4000, 300, 1024}, // very wide: capped, shorter than ThumbShortSide
	} {
		if got := thumbSide(c.w, c.h); got != c.want {
			t.Errorf("thumbSide(%d, %d) = %d, want %d", c.w, c.h, got, c.want)
		}
	}
}
