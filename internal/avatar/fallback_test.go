package avatar

import (
	"bytes"
	"image/png"
	"testing"
)

func TestFallbackGeneratorDeterministicPNG(t *testing.T) {
	g := NewFallbackGenerator()
	first, err := g.Image(" User@Example.com ", 64)
	if err != nil {
		t.Fatalf("Image: %v", err)
	}
	if first.ContentType != "image/png" {
		t.Fatalf("content type = %q, want image/png", first.ContentType)
	}
	decoded, err := png.Decode(bytes.NewReader(first.Data))
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	if bounds := decoded.Bounds(); bounds.Dx() != 64 || bounds.Dy() != 64 {
		t.Fatalf("bounds = %v, want 64x64", bounds)
	}

	second, err := g.Image("user@example.com", 64)
	if err != nil {
		t.Fatalf("second Image: %v", err)
	}
	if !bytes.Equal(first.Data, second.Data) {
		t.Fatal("same email should generate identical avatar")
	}

	other, err := g.Image("other@example.com", 64)
	if err != nil {
		t.Fatalf("other Image: %v", err)
	}
	if bytes.Equal(first.Data, other.Data) {
		t.Fatal("different emails should generate different avatars")
	}

	small, err := g.Image("user@example.com", 1)
	if err != nil {
		t.Fatalf("small Image: %v", err)
	}
	decodedSmall, err := png.Decode(bytes.NewReader(small.Data))
	if err != nil {
		t.Fatalf("decode small png: %v", err)
	}
	if bounds := decodedSmall.Bounds(); bounds.Dx() != MinSize || bounds.Dy() != MinSize {
		t.Fatalf("small bounds = %v, want %dx%d", bounds, MinSize, MinSize)
	}
}

func TestFallbackGeneratorUnsupportedLocalPart(t *testing.T) {
	g := NewFallbackGenerator()
	image, err := g.Image("用户@example.com", 32)
	if err != nil {
		t.Fatalf("Image: %v", err)
	}
	decoded, err := png.Decode(bytes.NewReader(image.Data))
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	if bounds := decoded.Bounds(); bounds.Dx() != 32 || bounds.Dy() != 32 {
		t.Fatalf("bounds = %v, want 32x32", bounds)
	}
}

func TestFallbackIdenticonSymmetricAndNonEmpty(t *testing.T) {
	g := NewFallbackGenerator()
	image, err := g.Image("user@example.com", 64)
	if err != nil {
		t.Fatalf("Image: %v", err)
	}
	decoded, err := png.Decode(bytes.NewReader(image.Data))
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	bounds := decoded.Bounds()
	corner := decoded.At(bounds.Min.X, bounds.Min.Y)
	colored := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if decoded.At(x, y) != corner {
				colored++
			}
			mirrorX := bounds.Min.X + bounds.Max.X - 1 - x
			if decoded.At(x, y) != decoded.At(mirrorX, y) {
				t.Fatalf("avatar not symmetric at (%d,%d) / (%d,%d)", x, y, mirrorX, y)
			}
		}
	}
	if colored == 0 {
		t.Fatal("avatar pattern should not be empty")
	}

	// 全零哈希也要点亮中心方块，避免空白图案。
	empty := identiconPattern([16]byte{})
	filled := false
	for row := 0; row < 5; row++ {
		for col := 0; col < 5; col++ {
			if empty[row][col] {
				filled = true
			}
		}
	}
	if !filled {
		t.Fatal("empty digest pattern should still have a filled cell")
	}
}
