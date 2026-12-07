package main

import (
	"bytes"
	"image/png"
	"os"
	"strings"
	"testing"
)

func TestDefaultFoxArtwork(t *testing.T) {
	svg, err := pwaAssets.ReadFile("pwa/icons/agent.svg")
	if err != nil {
		t.Fatal(err)
	}
	fox, err := pwaAssets.ReadFile("pwa/icons/daemon-fox.svg")
	if err != nil || !bytes.Equal(svg, fox) {
		t.Fatalf("compatibility favicon must contain the default fox: %v", err)
	}
	for _, geometry := range []string{`viewBox="0 0 128 128"`, `rx="19"`, `fill="#513439"`, `fill="#e87956"`, `fill="#f8d7b2"`} {
		if !strings.Contains(string(svg), geometry) {
			t.Errorf("approved Red fox geometry missing %s", geometry)
		}
	}
	for _, path := range []string{"apps/android/app/src/main/res/drawable-nodpi/agent_icon.png", "apps/windows/Daemon.App/Assets/Daemon.png"} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		size := img.Bounds().Dx()
		// Windows composites the cutout corners against the shell, not the app palette.
		corner := [4]uint32{0x1b, 0x17, 0x18, 0xff}
		if strings.HasPrefix(path, "apps/windows/") {
			corner = [4]uint32{}
		}
		for _, pixel := range []struct {
			x, y int
			rgba [4]uint32
		}{
			{size / 2, size / 2, [4]uint32{0xe8, 0x79, 0x56, 0xff}},
			{size / 2, size / 10, [4]uint32{0x51, 0x34, 0x39, 0xff}},
			{0, 0, corner},
		} {
			r, g, b, a := img.At(pixel.x, pixel.y).RGBA()
			if got := [4]uint32{r >> 8, g >> 8, b >> 8, a >> 8}; got != pixel.rgba {
				t.Errorf("%s pixel (%d,%d) = %v, want %v", path, pixel.x, pixel.y, got, pixel.rgba)
			}
		}
	}
}
