package avatar

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"strconv"
	"strings"
	"sync"
)

const (
	// maxFallbackEntries 是生成头像内存缓存的最大条目数。
	maxFallbackEntries = 512
	// maxFallbackBytes 是生成头像内存缓存的最大总字节数（8 MiB）。
	maxFallbackBytes = 8 << 20
	// fallbackSupersample 是生成头像的字符掩码超采样倍数（抗锯齿）。
	fallbackSupersample = 4
)

// 5x7 点阵字形，仅包含 A-Z、0-9 与问号兜底。
var fallbackGlyphs = map[byte][7]string{
	'A': {"01110", "10001", "10001", "11111", "10001", "10001", "10001"},
	'B': {"11110", "10001", "10001", "11110", "10001", "10001", "11110"},
	'C': {"01111", "10000", "10000", "10000", "10000", "10000", "01111"},
	'D': {"11110", "10001", "10001", "10001", "10001", "10001", "11110"},
	'E': {"11111", "10000", "10000", "11110", "10000", "10000", "11111"},
	'F': {"11111", "10000", "10000", "11110", "10000", "10000", "10000"},
	'G': {"01111", "10000", "10000", "10111", "10001", "10001", "01111"},
	'H': {"10001", "10001", "10001", "11111", "10001", "10001", "10001"},
	'I': {"11111", "00100", "00100", "00100", "00100", "00100", "11111"},
	'J': {"00111", "00010", "00010", "00010", "00010", "10010", "01100"},
	'K': {"10001", "10010", "10100", "11000", "10100", "10010", "10001"},
	'L': {"10000", "10000", "10000", "10000", "10000", "10000", "11111"},
	'M': {"10001", "11011", "10101", "10101", "10001", "10001", "10001"},
	'N': {"10001", "11001", "10101", "10011", "10001", "10001", "10001"},
	'O': {"01110", "10001", "10001", "10001", "10001", "10001", "01110"},
	'P': {"11110", "10001", "10001", "11110", "10000", "10000", "10000"},
	'Q': {"01110", "10001", "10001", "10001", "10101", "10010", "01101"},
	'R': {"11110", "10001", "10001", "11110", "10100", "10010", "10001"},
	'S': {"01111", "10000", "10000", "01110", "00001", "00001", "11110"},
	'T': {"11111", "00100", "00100", "00100", "00100", "00100", "00100"},
	'U': {"10001", "10001", "10001", "10001", "10001", "10001", "01110"},
	'V': {"10001", "10001", "10001", "10001", "10001", "01010", "00100"},
	'W': {"10001", "10001", "10001", "10101", "10101", "11011", "10001"},
	'X': {"10001", "10001", "01010", "00100", "01010", "10001", "10001"},
	'Y': {"10001", "10001", "01010", "00100", "00100", "00100", "00100"},
	'Z': {"11111", "00001", "00010", "00100", "01000", "10000", "11111"},
	'0': {"01110", "10001", "10011", "10101", "11001", "10001", "01110"},
	'1': {"00100", "01100", "00100", "00100", "00100", "00100", "01110"},
	'2': {"01110", "10001", "00001", "00010", "00100", "01000", "11111"},
	'3': {"11110", "00001", "00001", "01110", "00001", "00001", "11110"},
	'4': {"00010", "00110", "01010", "10010", "11111", "00010", "00010"},
	'5': {"11111", "10000", "11110", "00001", "00001", "10001", "01110"},
	'6': {"00110", "01000", "10000", "11110", "10001", "10001", "01110"},
	'7': {"11111", "00001", "00010", "00100", "01000", "01000", "01000"},
	'8': {"01110", "10001", "10001", "01110", "10001", "10001", "01110"},
	'9': {"01110", "10001", "10001", "01111", "00001", "00010", "01100"},
	'?': {"01110", "10001", "00001", "00010", "00100", "00000", "00100"},
}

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

	glyph, ok := fallbackGlyphs[fallbackLetter(email)]
	if !ok {
		glyph = fallbackGlyphs['?']
	}

	hi := size * fallbackSupersample
	mask := make([]byte, hi*hi)
	// 7 行字形高度占画布的 56%，12.5% 左右留白。
	cell := float64(hi) * 0.08
	x0 := (float64(hi) - 5*cell) / 2
	y0 := (float64(hi) - 7*cell) / 2
	for row := 0; row < 7; row++ {
		line := glyph[row]
		for col := 0; col < 5; col++ {
			if line[col] != '1' {
				continue
			}
			x1 := int(math.Round(x0 + float64(col)*cell))
			x2 := int(math.Round(x0 + float64(col+1)*cell))
			y1 := int(math.Round(y0 + float64(row)*cell))
			y2 := int(math.Round(y0 + float64(row+1)*cell))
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

// fallbackHue 与前端 avatarStyle 的色相算法保持一致。
func fallbackHue(email string) int {
	hash := 0
	for _, char := range email {
		hash = (hash*31 + int(char)) % 360
	}
	return hash
}

// fallbackLetter 取邮箱本地部分的第一个 ASCII 字母或数字，否则使用问号。
func fallbackLetter(email string) byte {
	local := email
	if index := strings.IndexByte(local, '@'); index >= 0 {
		local = local[:index]
	}
	for _, char := range local {
		switch {
		case char >= 'a' && char <= 'z':
			return byte(char - 'a' + 'A')
		case char >= 'A' && char <= 'Z':
			return byte(char)
		case char >= '0' && char <= '9':
			return byte(char)
		}
	}
	return '?'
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
