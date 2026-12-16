package avatar

import (
	"bytes"
	"crypto/md5"
	"image"
	"image/color"
	"image/png"
	"math"
	"strconv"
	"sync"
)

const (
	// maxFallbackEntries 是生成头像内存缓存的最大条目数。
	maxFallbackEntries = 512
	// maxFallbackBytes 是生成头像内存缓存的最大总字节数（8 MiB）。
	maxFallbackBytes = 8 << 20
	// fallbackSupersample 是生成头像的图案掩码超采样倍数（抗锯齿）。
	fallbackSupersample = 4
)

// FallbackGenerator 生成并缓存确定性的默认头像 PNG。
type FallbackGenerator struct {
	mu         sync.Mutex
	entries    map[string]CachedImage
	order      []string
	totalBytes int
}

// NewFallbackGenerator 创建带容量上限内存缓存的默认头像生成器。
func NewFallbackGenerator() *FallbackGenerator {
	return &FallbackGenerator{entries: make(map[string]CachedImage)}
}

// Image 返回邮箱对应的确定性默认头像 PNG；同一邮箱与尺寸结果一致。
func (g *FallbackGenerator) Image(email string, size int) (*CachedImage, error) {
	normalized := NormalizeEmail(email)
	clamped := ClampSize(size)
	key := normalized + "|" + strconv.Itoa(clamped)

	g.mu.Lock()
	if cached, ok := g.entries[key]; ok {
		g.mu.Unlock()
		return &cached, nil
	}
	g.mu.Unlock()

	data, err := renderFallbackPNG(normalized, clamped)
	if err != nil {
		return nil, err
	}
	generated := CachedImage{Data: data, ContentType: "image/png"}
	cached := g.put(key, generated)
	return &cached, nil
}

func (g *FallbackGenerator) put(key string, image CachedImage) CachedImage {
	if len(image.Data) > maxFallbackBytes {
		return image
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.entries == nil {
		g.entries = make(map[string]CachedImage)
	}
	if existing, ok := g.entries[key]; ok {
		return existing
	}
	for len(g.entries) >= maxFallbackEntries || g.totalBytes+len(image.Data) > maxFallbackBytes {
		if len(g.order) == 0 {
			break
		}
		oldest := g.order[0]
		g.order = g.order[1:]
		if entry, ok := g.entries[oldest]; ok {
			g.totalBytes -= len(entry.Data)
			delete(g.entries, oldest)
		}
	}
	g.entries[key] = image
	g.order = append(g.order, key)
	g.totalBytes += len(image.Data)
	return image
}

func renderFallbackPNG(email string, size int) ([]byte, error) {
	hue := fallbackHue(email)
	background := hslToRGB(float64(hue), 0.78, 0.92)
	foreground := hslToRGB(float64(hue), 0.72, 0.36)
	pattern := identiconPattern(md5.Sum([]byte(email)))

	hi := size * fallbackSupersample
	mask := make([]byte, hi*hi)
	// 图案占画布 68%，留白让圆形裁切不会切掉边角方块。
	gridSpan := float64(hi) * 0.68
	pitch := gridSpan / 5
	block := pitch * 0.86
	x0 := (float64(hi) - gridSpan) / 2
	y0 := (float64(hi) - gridSpan) / 2
	for row := 0; row < 5; row++ {
		for col := 0; col < 3; col++ {
			if !pattern[row][col] {
				continue
			}
			left := x0 + float64(col)*pitch + (pitch-block)/2
			top := y0 + float64(row)*pitch + (pitch-block)/2
			x1 := int(math.Round(left))
			x2 := int(math.Round(left + block))
			y1 := int(math.Round(top))
			y2 := int(math.Round(top + block))
			for y := y1; y < y2; y++ {
				if y < 0 || y >= hi {
					continue
				}
				offset := y * hi
				for x := x1; x < x2; x++ {
					if x >= 0 && x < hi {
						mask[offset+x] = 1
					}
				}
			}
		}
	}
	// 直接镜像左半边掩码，保证最终像素严格左右对称。
	for y := 0; y < hi; y++ {
		row := mask[y*hi : (y+1)*hi]
		for x := 0; x < hi/2; x++ {
			row[hi-1-x] = row[x]
		}
	}

	img := image.NewRGBA(image.Rect(0, 0, size, size))
	const samples = fallbackSupersample * fallbackSupersample
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			covered := 0
			for sy := 0; sy < fallbackSupersample; sy++ {
				offset := (y*fallbackSupersample+sy)*hi + x*fallbackSupersample
				for sx := 0; sx < fallbackSupersample; sx++ {
					if mask[offset+sx] != 0 {
						covered++
					}
				}
			}
			uncovered := samples - covered
			idx := img.PixOffset(x, y)
			img.Pix[idx] = uint8((int(foreground.R)*covered + int(background.R)*uncovered + samples/2) / samples)
			img.Pix[idx+1] = uint8((int(foreground.G)*covered + int(background.G)*uncovered + samples/2) / samples)
			img.Pix[idx+2] = uint8((int(foreground.B)*covered + int(background.B)*uncovered + samples/2) / samples)
			img.Pix[idx+3] = 255
		}
	}

	var buf bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// identiconPattern 用哈希前 15 位生成左侧 3 列，并左右镜像为 5x5 对称图案。
func identiconPattern(digest [16]byte) [5][5]bool {
	var pattern [5][5]bool
	filled := false
	for row := 0; row < 5; row++ {
		for col := 0; col < 3; col++ {
			index := row*3 + col
			on := digest[index/8]&(1<<uint(index%8)) != 0
			pattern[row][col] = on
			pattern[row][4-col] = on
			if on {
				filled = true
			}
		}
	}
	// 全空图案没有辨识度，至少点亮中心方块。
	if !filled {
		pattern[2][2] = true
	}
	return pattern
}

// fallbackHue 与前端 avatarStyle 的色相算法保持一致。
func fallbackHue(email string) int {
	hash := 0
	for _, char := range email {
		hash = (hash*31 + int(char)) % 360
	}
	return hash
}

func hslToRGB(hue, saturation, lightness float64) color.RGBA {
	h := math.Mod(hue, 360)
	if h < 0 {
		h += 360
	}
	chroma := (1 - math.Abs(2*lightness-1)) * saturation
	x := chroma * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := lightness - chroma/2
	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = chroma, x, 0
	case h < 120:
		r, g, b = x, chroma, 0
	case h < 180:
		r, g, b = 0, chroma, x
	case h < 240:
		r, g, b = 0, x, chroma
	case h < 300:
		r, g, b = x, 0, chroma
	default:
		r, g, b = chroma, 0, x
	}
	return color.RGBA{
		R: uint8(math.Round((r + m) * 255)),
		G: uint8(math.Round((g + m) * 255)),
		B: uint8(math.Round((b + m) * 255)),
		A: 255,
	}
}
