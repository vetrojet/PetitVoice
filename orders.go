package main

import (
	_ "embed"

	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

//go:embed recipes.txt
var recipeData string

type orderHelper struct {
	root        string
	next        time.Time
	shown       bool
	kitchenSeen time.Time
	auto        bool
	last        string
}

func board(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(s, "принять заказ") || strings.Contains(s, "заказ с неизвестной планеты") || strings.Contains(s, "плата за доставку") || strings.Contains(s, "заказчик:")
}
func (o *orderHelper) due(s string) bool { return time.Now().After(o.next) && board(s) }
func (o *orderHelper) hide() {
	o.kitchenSeen = time.Time{}
	o.auto = false
	if o.shown {
		os.Remove(filepath.Join(o.root, "orders.visible"))
		o.shown = false
	}
}
func (o *orderHelper) toggle() {
	seen := o.kitchenSeen
	defer func() { o.kitchenSeen = seen; info("hint_visibility", map[string]any{"visible": o.shown}) }()
	if o.shown {
		o.hide()
		return
	}
	if e := os.WriteFile(filepath.Join(o.root, "orders.visible"), []byte("1"), 0644); e == nil {
		o.shown = true
	}
}
func dishKey(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ReplaceAll(strings.ToLower(s), "ё", "е"), func(r rune) bool { return !unicode.IsLetter(r) }), " ")
}
func dishes(s string) []string {
	names := strings.Split(recipeData, "\n")
	keys := make([]string, len(names))
	for i, n := range names {
		keys[i] = dishKey(n)
	}
	var out []string
	for _, part := range strings.Split(strings.ReplaceAll(s, "…", "..."), "...") {
		words := strings.Fields(dishKey(part))
		for i := range words {
			key := strings.Join(words[i:], " ")
			if len([]rune(key)) < 5 {
				break
			}
			hit := -1
			for j, k := range keys {
				if strings.HasPrefix(k, key) {
					if hit >= 0 {
						hit = -2
						break
					}
					hit = j
				}
			}
			if hit >= 0 {
				out = append(out, strings.TrimSpace(names[hit]))
				break
			}
		}
	}
	return out
}
func (o *orderHelper) read(path string, request func(string) (string, error), manual bool, boxes *[]boardWord) {
	o.next = time.Now().Add(4 * time.Second)
	ok, e := captureArea(path, true)
	if e != nil {
		problem("order_capture", e)
		return
	}
	if !ok {
		return
	}
	s, e := request(path)
	if e != nil {
		problem("order_ocr", e)
		return
	}
	s = strings.ToLower(s)
	if !board(s) {
		return
	}
	list := dishes(s)
	total := strings.Count(s, "заказчик:") + strings.Count(s, "заказ с неизвестной планеты")
	if len(list) == 0 || len(list) > total {
		return
	}
	prices := boardPrices(*boxes, list, path, request)
	body, priced := formatOrders(list, prices, total)
	if !manual && body == o.last {
		return
	}
	bodyWithTime := body + "\n\nСнимок " + time.Now().Format("02.01 15:04") + "   ·   F6 скрыть"
	dest := filepath.Join(o.root, "orders.txt")
	if e = os.WriteFile(dest+".tmp", []byte(bodyWithTime), 0644); e == nil {
		e = os.Rename(dest+".tmp", dest)
	}
	if e != nil {
		problem("orders_save", e)
		return
	}
	o.last = body
	info("orders_saved", map[string]any{"matched": len(list), "cards": total, "priced": priced})
	if manual && !o.shown {
		o.toggle()
	}
}

func watchHintKey(press chan<- struct{}, quit <-chan struct{}) {
	tick := time.NewTicker(12 * time.Millisecond)
	defer tick.Stop()
	held := false
	for {
		select {
		case <-quit:
			return
		case <-tick.C:
			down := call(user32, "GetAsyncKeyState", 117)&0x8000 != 0
			if down && !held {
				select {
				case press <- struct{}{}:
				default:
				}
			}
			held = down
		}
	}
}
func (o *orderHelper) kitchen(text string, now time.Time) {
	if strings.Contains(strings.ToLower(text), "на готовку по") {
		first := o.kitchenSeen.IsZero()
		o.kitchenSeen = now
		if first && !o.shown {
			if _, err := os.Stat(filepath.Join(o.root, "orders.txt")); err == nil {
				o.toggle()
				o.auto = o.shown
			}
		}
	} else if !o.kitchenSeen.IsZero() && now.Sub(o.kitchenSeen) > 2*time.Second {
		o.kitchenSeen = time.Time{}
		if o.auto {
			o.hide()
		}
	}
}
