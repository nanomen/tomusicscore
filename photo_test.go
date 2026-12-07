package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPrepareSmallAndFaintStaff(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		gap, wantScale, lines int
	}{
		{"small", 5, 4, 5}, {"medium", 10, 2, 5}, {"large", 20, 1, 5}, {"four lines", 5, 1, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := image.NewGray(image.Rect(0, 0, 300, 140))
			for i := range page.Pix {
				page.Pix[i] = 235
			}
			for line := 0; line < tc.lines; line++ {
				for x := 3; x < 297; x++ {
					page.SetGray(x, 9+line*tc.gap, color.Gray{Y: 150})
				}
			}
			dir := t.TempDir()
			src := filepath.Join(dir, "input.png")
			if err := writePage(src, page); err != nil {
				t.Fatal(err)
			}
			result, err := preparePhoto(context.Background(), src, dir)
			if err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(result.path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			img, err := png.Decode(f)
			if err != nil {
				t.Fatal(err)
			}
			bounds := img.Bounds()
			if result.smallStaff != (tc.wantScale > 1) || bounds.Dx() != 300*tc.wantScale || bounds.Dy() != 140*tc.wantScale {
				t.Fatalf("prepared %v at %v", result, bounds)
			}
			if tc.wantScale > 1 && math.Abs(staffSpacing(whiteBackground(img))-float64(tc.gap*tc.wantScale)) > 1 {
				t.Fatal("lost staff lines")
			}
		})
	}
}

func TestPhotoOrientationAndWhitePaper(t *testing.T) {
	tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 1, 3, 0, 1, 0, 0, 0, 6, 0, 0, 0, 0, 0, 0, 0}
	jpeg := append([]byte{255, 216, 255, 225, 0, byte(len(tiff) + 8), 'E', 'x', 'i', 'f', 0, 0}, tiff...)
	var chunk bytes.Buffer
	chunk.WriteString("\x89PNG\r\n\x1a\n")
	binary.Write(&chunk, binary.BigEndian, uint32(len(tiff)))
	chunk.WriteString("eXIf")
	chunk.Write(tiff)
	chunk.Write(make([]byte, 4))
	for _, encoded := range [][]byte{jpeg, chunk.Bytes()} {
		if got := photoOrientation(encoded); got != 6 {
			t.Fatalf("EXIF orientation %d", got)
		}
		for i := range encoded {
			photoOrientation(encoded[:i])
		}
	}
	im := image.NewGray(image.Rect(0, 0, 3, 2))
	copy(im.Pix, []byte{1, 2, 3, 4, 5, 6})
	want := [][]byte{{1, 2, 3, 4, 5, 6}, {3, 2, 1, 6, 5, 4}, {6, 5, 4, 3, 2, 1}, {4, 5, 6, 1, 2, 3}, {1, 4, 2, 5, 3, 6}, {4, 1, 5, 2, 6, 3}, {6, 3, 5, 2, 4, 1}, {3, 6, 2, 5, 1, 4}}
	for i, w := range want {
		if got := orientPage(im, i+1); !bytes.Equal(got.Pix, w) {
			t.Fatalf("orientation %d: %v", i+1, got.Pix)
		}
	}
	alpha := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	alpha.SetNRGBA(1, 0, color.NRGBA{A: 255})
	if got := whiteBackground(alpha).Pix; !bytes.Equal(got, []byte{255, 0}) {
		t.Fatal(got)
	}
}

func TestPhotoBoundsBeforeDecode(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	b := data.Bytes()
	binary.BigEndian.PutUint32(b[16:], 8000)
	binary.BigEndian.PutUint32(b[20:], 8000)
	binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
	dir := t.TempDir()
	src := filepath.Join(dir, "oversized.png")
	if err := os.WriteFile(src, b, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := preparePhoto(context.Background(), src, dir); err == nil || !strings.Contains(err.Error(), "48 Мп") {
		t.Fatal(err)
	}
}

func TestUncertainBars(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine.log")
	data := "S1 MeasureStack#2 no correct rhythm\nS1 MeasureStack#2 no correct rhythm\nS2 MeasureStack#12 no correct rhythm\n"
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if got := uncertainBars([]string{path}); !reflect.DeepEqual(got, []string{"2", "12"}) {
		t.Fatal(got)
	}
}
