package web

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"sync"
)

// The dashboard installs as a phone app (PWA): a manifest, icons and a
// service worker. The worker never caches financial data; it only shows an
// offline notice when the network is down (PLAN.md section 9).

func (s *Server) manifest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/manifest+json")
	json.NewEncoder(w).Encode(map[string]any{
		"name":             "Finance",
		"short_name":       "Finance",
		"start_url":        "/",
		"scope":            "/",
		"display":          "standalone",
		"background_color": "#0d0d0d",
		"theme_color":      "#2a78d6",
		"icons": []map[string]string{
			{"src": "/static/icon-192.png", "sizes": "192x192", "type": "image/png"},
			{"src": "/static/icon-512.png", "sizes": "512x512", "type": "image/png"},
			{"src": "/static/icon-512.png", "sizes": "512x512", "type": "image/png", "purpose": "maskable"},
			{"src": "/static/icon.svg", "sizes": "any", "type": "image/svg+xml"},
		},
	})
}

const serviceWorkerJS = `// Finance service worker: network only. Financial data is never cached;
// the only cached file is the offline notice.
const OFFLINE = "/static/offline.html";
self.addEventListener("install", (e) => {
  e.waitUntil(caches.open("finance-v1").then((c) => c.add(OFFLINE)).then(() => self.skipWaiting()));
});
self.addEventListener("activate", (e) => {
  e.waitUntil(caches.keys().then((keys) => Promise.all(keys.filter((k) => k !== "finance-v1").map((k) => caches.delete(k))))
    .then(() => self.clients.claim()));
});
self.addEventListener("fetch", (e) => {
  if (e.request.mode !== "navigate") return; // let the browser handle everything else
  e.respondWith(fetch(e.request).catch(() => caches.match(OFFLINE)));
});
`

func (s *Server) serviceWorker(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Service-Worker-Allowed", "/")
	w.Write([]byte(serviceWorkerJS))
}

var (
	iconOnce sync.Once
	icons    map[int][]byte
)

// appIcon draws the app icon: a blue tile with three white chart bars.
func appIcon(size int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	blue := color.RGBA{0x2a, 0x78, 0xd6, 0xff}
	white := color.RGBA{0xff, 0xff, 0xff, 0xff}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.Set(x, y, blue)
		}
	}
	// Bars inside the maskable safe zone (central 60%).
	unit := size / 10
	base := size - 3*unit
	bars := []struct{ x, h int }{{3 * unit, 2 * unit}, {9 * unit / 2, 3 * unit}, {6 * unit, 4 * unit}}
	for _, b := range bars {
		for y := base - b.h; y < base; y++ {
			for x := b.x; x < b.x+unit; x++ {
				img.Set(x, y, white)
			}
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

func (s *Server) iconPNG(size int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		iconOnce.Do(func() { icons = map[int][]byte{192: appIcon(192), 512: appIcon(512)} })
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=604800")
		w.Write(icons[size])
	}
}
