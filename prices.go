package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type boardWord struct {
	Text        string
	X, W, Cy, H float64
}

func priceDigits(s string) int {
	s = strings.TrimLeft(strings.TrimSpace(s), "0ОоOo")
	v, e := strconv.Atoi(s)
	if e != nil || v < 10 || v > 9999 {
		return 0
	}
	return v
}
func retryPrice(path string, w boardWord, request func(string) (string, error)) int {
	f, e := os.Open(path)
	if e != nil {
		return 0
	}
	defer f.Close()
	img, e := png.Decode(f)
	if e != nil {
		return 0
	}
	x, y, h := int(w.X+w.H*1.08), int(w.Cy), int(w.H)
	width := int(w.X+w.W) - x
	if width < 1 || h < 5 {
		return 0
	}
	patch := image.NewGray(image.Rect(0, 0, (width+h)*3, h*6))
	for j := 0; j < h*6; j++ {
		for i := 0; i < (width+h)*3; i++ {
			dx := i/3 - h/2
			g := uint8(255)
			if dx >= 0 && dx < width+3 {
				r, _, b, _ := img.At(x+dx, y+j/3-h).RGBA()
				if int(r)-int(b) > 45*257 {
					g = 0
				}
			}
			patch.SetGray(i, j, color.Gray{Y: g})
		}
	}
	tmp := filepath.Join(filepath.Dir(path), "price.png")
	out, e := os.Create(tmp)
	if e != nil {
		return 0
	}
	defer os.Remove(tmp)
	e = png.Encode(out, patch)
	out.Close()
	if e != nil {
		return 0
	}
	s, e := request(tmp)
	if e != nil {
		return 0
	}
	return priceDigits(strings.ReplaceAll(s, " ", ""))
}
func boardPrices(words []boardWord, list []string, path string, request func(string) (string, error)) []int {
	prices := make([]int, len(list))
	var scales []float64
	for _, w := range words {
		switch dishKey(w.Text) {
		case "заказчик":
			scales = append(scales, w.W/115)
		case "неизвестной":
			scales = append(scales, w.W/138)
		}
	}
	if len(scales) == 0 {
		return prices
	}
	sort.Float64s(scales)
	k := scales[len(scales)/2]
	sort.SliceStable(words, func(i, j int) bool { return words[i].Cy < words[j].Cy })
	idx := 0
	for len(words) > 0 && idx < len(list) {
		end := 1
		for end < len(words) && words[end].Cy-words[0].Cy < 12*k {
			end++
		}
		row := words[:end]
		words = words[end:]
		sort.Slice(row, func(i, j int) bool { return row[i].X < row[j].X })
		for a, start := range row {
			if idx >= len(list) {
				break
			}
			name := dishKey(list[idx])
			if !strings.HasPrefix(name, dishKey(start.Text)+" ") && name != dishKey(start.Text) {
				continue
			}
			var parts []string
			for _, part := range row[a:] {
				if part.X-start.X > 175*k {
					break
				}
				parts = append(parts, part.Text)
				if strings.Contains(part.Text, "...") || strings.Contains(part.Text, "…") || dishKey(strings.Join(parts, " ")) == name {
					break
				}
			}
			got := dishes(strings.Join(parts, " "))
			if len(got) != 1 || got[0] != list[idx] {
				continue
			}
			for _, w := range words {
				if math.Abs(w.Cy-start.Cy-104*k) > 16*k || math.Abs(w.X+w.W/2-start.X) > 58*k || w.H < 18*k {
					continue
				}
				v := priceDigits(w.Text)
				if v == 0 && w.W > 2.6*w.H && request != nil {
					v = retryPrice(path, w, request)
				}
				if v > 0 {
					prices[idx] = v
					break
				}
			}
			idx++
		}
	}
	return prices
}
func formatOrders(list []string, prices []int, total int) (string, int) {
	body := fmt.Sprintf("Звездокад   ·   %d из %d   ·   монеты\n", len(list), total)
	n := 0
	for i, name := range list {
		v := "?"
		if prices[i] > 0 {
			v = strconv.Itoa(prices[i])
			n++
		}
		body += "\n" + v + "  ·  " + name
	}
	return body, n
}
