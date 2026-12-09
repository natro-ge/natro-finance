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
		"name":             "Natro Finance",
		"short_name":       "Finance",
		"start_url":        "/",
		"scope":            "/",
		"display":          "standalone",
		"background_color": "#000000",
		"theme_color":      "#000000",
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

// appIcon draws the app icon, as static/icon.svg draws it on a 64 grid:
// Natro's green dot with three white chart bars, on a black tile. Full
// bleed, as it's also the maskable icon; the dot stays in its safe zone.
func appIcon(size int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	unit := float64(size) / 64
	const samples = 4 // per side, for smooth edges
	bars := [][4]float64{{21, 34, 27, 42}, {29, 30, 35, 42}, {37, 26, 43, 42}}
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var r, g, b float64
			for sy := 0; sy < samples; sy++ {
				for sx := 0; sx < samples; sx++ {
					x := (float64(px) + (float64(sx)+0.5)/samples) / unit
					y := (float64(py) + (float64(sy)+0.5)/samples) / unit
					cr, cg, cb := 0.0, 0.0, 0.0 // the black tile
					if dx, dy := x-32, y-32; dx*dx+dy*dy <= 22*22 {
						t := (x + y - 20) / 88 // along the diagonal, #10820c to #0fb912
						cr, cg, cb = 0x10+t*(0x0f-0x10), 0x82+t*(0xb9-0x82), 0x0c+t*(0x12-0x0c)
						for _, bar := range bars {
							if x >= bar[0] && x < bar[2] && y >= bar[1] && y < bar[3] {
								cr, cg, cb = 0xff, 0xff, 0xff
							}
						}
					}
					r, g, b = r+cr, g+cg, b+cb
				}
			}
			n := float64(samples * samples)
			img.Set(px, py, color.RGBA{uint8(r/n + 0.5), uint8(g/n + 0.5), uint8(b/n + 0.5), 0xff})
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
