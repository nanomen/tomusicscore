package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
)

const maxPhotoPixels = 48_000_000
const maxPhotoSide = 32767

type photoInput struct {
	path       string
	grayscale  string
	smallStaff bool
}

// The caller limits the encoded file to maxFileSize. Check decoded dimensions
// before allocating the page, and apply the same limit to its enlargement.
func preparePhoto(ctx context.Context, source, dir string) (photoInput, error) {
	var result photoInput
	raw, err := os.ReadFile(source)
	if err != nil {
		return result, err
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return result, errors.New("Не удалось прочитать изображение. Сохраните страницу как JPEG или PNG.")
	}
	if config.Width > maxPhotoSide || config.Height > maxPhotoSide || int64(config.Width)*int64(config.Height) > maxPhotoPixels {
		return result, errors.New("Изображение слишком велико. Допускается до 48 Мп и до 32 767 пикселей по стороне.")
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return result, errors.New("Изображение повреждено. Попробуйте загрузить исходный файл.")
	}
	page := whiteBackground(src)
	page = orientPage(page, photoOrientation(raw))
	stretchContrast(page)
	result.path = filepath.Join(dir, "input.png")
	gap := staffSpacing(page)
	result.smallStaff = gap > 0 && gap < 15
	if result.smallStaff {
		w, h := page.Rect.Dx(), page.Rect.Dy()
		scale := min(4, math.Ceil(20/gap), math.Sqrt(float64(maxPhotoPixels)/float64(w*h)), float64(maxPhotoSide)/float64(max(w, h)))
		evenPaper := gap >= 6 && hasLightBackground(page)
		page, err = enlargeGray(ctx, page, int(float64(w)*scale), int(float64(h)*scale))
		if err != nil {
			return result, err
		}
		if gap < 6 {
			// At this resolution antialiasing often leaves single-pixel
			// staff lines light gray. Keep their edges for the adaptive filter.
			var lut [256]byte
			for i := range lut {
				lut[i] = byte(math.Round(float64(i) * math.Sqrt(float64(i)/255)))
			}
			for i, v := range page.Pix {
				page.Pix[i] = lut[v]
			}
		}
		if evenPaper {
			if ink := separateInk(page); math.Abs(staffSpacing(ink)-gap*scale) <= max(1, gap*scale*0.1) {
				result.grayscale = filepath.Join(dir, "gray.png")
				if err := writePage(result.grayscale, page); err != nil {
					return result, err
				}
				page = ink
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	return result, writePage(result.path, page)
}

func writePage(target string, page *image.Gray) error {
	f, err := os.Create(target)
	if err != nil {
		return err
	}
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	err = enc.Encode(f, page)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func whiteBackground(src image.Image) *image.Gray {
	if gray, ok := src.(*image.Gray); ok && gray.Stride == gray.Rect.Dx() && len(gray.Pix) == gray.Rect.Dx()*gray.Rect.Dy() {
		return gray
	}
	page := image.NewGray(src.Bounds())
	draw.Draw(page, page.Rect, image.White, image.Point{}, draw.Src)
	draw.Draw(page, page.Rect, src, src.Bounds().Min, draw.Over)
	return page
}

func stretchContrast(page *image.Gray) {
	low, high := byte(255), byte(0)
	for _, v := range page.Pix {
		low, high = min(low, v), max(high, v)
	}
	if low == high || (low == 0 && high == 255) {
		return
	}
	var lut [256]byte
	for i := int(low); i <= int(high); i++ {
		lut[i] = byte((i - int(low)) * 255 / int(high-low))
	}
	for i, v := range page.Pix {
		page.Pix[i] = lut[v]
	}
}

// Uniform white paper allows a global threshold to preserve small holes in
// whole and half notes. Leave shaded photos to Audiveris's adaptive filter.
func hasLightBackground(page *image.Gray) bool {
	w, h := page.Rect.Dx(), page.Rect.Dy()
	for row := 0; row < 4; row++ {
		for col := 0; col < 4; col++ {
			var light, total int
			for y := row * h / 4; y < (row+1)*h/4; y += 3 {
				for x := col * w / 4; x < (col+1)*w/4; x += 3 {
					if page.Pix[y*page.Stride+x] >= 230 {
						light++
					}
					total++
				}
			}
			if light*2 < total {
				return false
			}
		}
	}
	return true
}

// Otsu's threshold maximizes the between-class variance of paper and ink.
func separateInk(page *image.Gray) *image.Gray {
	var hist [256]int
	var sum float64
	for _, v := range page.Pix {
		hist[v]++
		sum += float64(v)
	}
	var dark int
	var darkSum, best float64
	var cutoff byte
	for i, count := range hist {
		dark += count
		light := len(page.Pix) - dark
		if dark == 0 || light == 0 {
			continue
		}
		darkSum += float64(i) * float64(count)
		delta := darkSum/float64(dark) - (sum-darkSum)/float64(light)
		variance := float64(dark) * float64(light) * delta * delta
		if variance > best {
			best = variance
			cutoff = byte(i)
		}
	}
	if best == 0 {
		return page
	}
	ink := image.NewGray(page.Rect)
	for i, v := range page.Pix {
		if v > cutoff {
			ink.Pix[i] = 255
		}
	}
	return ink
}

func median(v []float64) float64 {
	sort.Float64s(v)
	return (v[(len(v)-1)/2] + v[len(v)/2]) / 2
}

// Look for groups of five thin, equally spaced lines in several independent
// vertical strips. Stems and lyrics usually do not line up in three strips.
func staffSpacing(page *image.Gray) float64 {
	w, h := page.Rect.Dx(), page.Rect.Dy()
	var estimates []float64
	for _, column := range []int{1, 3, 5, 7, 9} {
		center, half := w*column/10, max(1, w/50)
		left, right := max(0, center-half), min(w, center+half+1)
		profile := make([]int, h)
		for y := range profile {
			sum := 0
			for _, v := range page.Pix[y*page.Stride+left : y*page.Stride+right] {
				sum += int(v)
			}
			profile[y] = (sum + (right-left)/2) / (right - left)
		}
		var lines []int
		for first := 1; first < h-1; {
			last := first
			for last+1 < h && profile[last+1] == profile[first] {
				last++
			}
			if last+1 < h && last-first < 6 && profile[first] < 212 && profile[first] < profile[first-1] && profile[last] < profile[last+1] {
				lines = append(lines, (first+last)/2)
			}
			first = last + 1
		}
		var gaps []float64
		for i := 4; i < len(lines); i++ {
			group := lines[i-4 : i+1]
			gap := float64(group[4]-group[0]) / 4
			if gap < 3 || gap > 64 {
				continue
			}
			matched := true
			for j := 1; j < 5; j++ {
				if math.Abs(float64(group[j]-group[0])-float64(j)*gap) > max(0.85, gap*.1) {
					matched = false
					break
				}
				bright := 0
				for _, v := range profile[group[j-1]+1 : group[j]] {
					bright = max(bright, v)
				}
				if bright-max(profile[group[j-1]], profile[group[j]]) < 12 {
					matched = false
					break
				}
			}
			if matched {
				gaps = append(gaps, gap)
			}
		}
		if len(gaps) > 0 {
			estimates = append(estimates, median(gaps))
		}
	}
	if len(estimates) >= 3 {
		gap := median(estimates)
		matches := 0
		for _, v := range estimates {
			if math.Abs(v-gap) <= 1 {
				matches++
			}
		}
		if matches >= 3 {
			return gap
		}
	}
	return 0
}

type filterWeights struct {
	first   int
	weights [6]float64
}

func lanczosWeights(src, dst int) []filterWeights {
	filters := make([]filterWeights, dst)
	scale := float64(src) / float64(dst)
	for i := range filters {
		center := (float64(i)+0.5)*scale - 0.5
		f := &filters[i]
		f.first = max(0, int(math.Floor(center))-2)
		var sum float64
		for j := 0; j < 6 && f.first+j < src; j++ {
			x := math.Pi * (float64(f.first+j) - center)
			var weight float64
			switch {
			case math.Abs(x) < 1e-9:
				weight = 1
			case math.Abs(x) < 3*math.Pi:
				weight = math.Sin(x) * math.Sin(x/3) / (x * x / 3)
			}
			f.weights[j] = weight
			sum += weight
		}
		for j := range f.weights {
			f.weights[j] /= sum
		}
	}
	return filters
}

// Separable Lanczos filter, with intermediate rows stored as single bytes.
func resizeRows(ctx context.Context, src *image.Gray, size int) (*image.Gray, error) {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	dst := image.NewGray(image.Rect(0, 0, h, size)) // transpose for the second pass
	filters := lanczosWeights(w, size)
	for y := 0; y < h; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row := src.Pix[y*src.Stride:][:w]
		for i, f := range filters {
			var v float64
			for j, p := range row[f.first:min(w, f.first+6)] {
				v += float64(p) * f.weights[j]
			}
			dst.Pix[i*dst.Stride+y] = byte(min(255, max(0, v+0.5)))
		}
	}
	return dst, nil
}

func enlargeGray(ctx context.Context, src *image.Gray, w, h int) (*image.Gray, error) {
	if w == src.Rect.Dx() && h == src.Rect.Dy() {
		return src, nil
	}
	rows, err := resizeRows(ctx, src, w)
	if err != nil {
		return nil, err
	}
	return resizeRows(ctx, rows, h)
}

// Read the orientation tag from the first TIFF directory in JPEG APP1 or PNG eXIf.
func photoOrientation(raw []byte) int {
	if bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")) {
		for p := 8; p+12 <= len(raw); {
			n := int64(binary.BigEndian.Uint32(raw[p:]))
			if n > int64(len(raw)-p-12) {
				break
			}
			if string(raw[p+4:p+8]) == "eXIf" {
				return tiffOrientation(raw[p+8 : p+8+int(n)])
			}
			p += 12 + int(n)
		}
	} else {
		for p := 2; p+4 <= len(raw) && raw[p] == 0xff; {
			tag := raw[p+1]
			if tag == 0xda || tag == 0xd9 {
				break
			}
			if tag == 0xff {
				p++
				continue
			}
			n := int(binary.BigEndian.Uint16(raw[p+2:]))
			if n < 2 || p+2+n > len(raw) {
				break
			}
			segment := raw[p+4 : p+2+n]
			if tag == 0xe1 && bytes.HasPrefix(segment, []byte("Exif\x00\x00")) {
				return tiffOrientation(segment[6:])
			}
			p += 2 + n
		}
	}
	return 1
}

func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(t[:4]) {
	case "II\x2a\x00":
		order = binary.LittleEndian
	case "MM\x00\x2a":
		order = binary.BigEndian
	default:
		return 1
	}
	pos := int64(order.Uint32(t[4:]))
	if pos < 8 || pos+2 > int64(len(t)) {
		return 1
	}
	n := int(order.Uint16(t[pos:]))
	entries := t[pos+2:]
	for i := 0; i < min(n, len(entries)/12); i++ {
		e := entries[i*12:]
		if order.Uint16(e) == 0x112 && order.Uint16(e[2:]) == 3 && order.Uint32(e[4:]) == 1 {
			return int(order.Uint16(e[8:]))
		}
	}
	return 1
}

func orientPage(src *image.Gray, orientation int) *image.Gray {
	if orientation < 2 || orientation > 8 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	rect := src.Rect
	if orientation >= 5 {
		rect = image.Rect(0, 0, h, w)
	}
	dst := image.NewGray(rect)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := x, y
			if orientation == 2 || orientation == 3 || orientation == 7 || orientation == 8 {
				dx = w - 1 - x
			}
			if orientation == 3 || orientation == 4 || orientation == 6 || orientation == 7 {
				dy = h - 1 - y
			}
			if orientation >= 5 {
				dx, dy = dy, dx
			}
			dst.Pix[dy*dst.Stride+dx] = src.Pix[y*src.Stride+x]
		}
	}
	return dst
}
