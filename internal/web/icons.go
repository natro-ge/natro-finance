package web

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"net/http"
	"sort"
	"strings"
	"sync"

	"tuxa.ge/finance/internal/store"
)

// Icons are solid glyphs on a 24×24 grid, served as one SVG sprite
// (/static/icons.svg) and drawn with <use>; they take the text colour. A few
// shapes follow Feather Icons (MIT, © 2013-2017 Cole Bemis) and Lucide (ISC,
// © Lucide Contributors).

// line draws a heavy stroke for the parts of a glyph that are lines.
func line(d string) string {
	return `<path fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" d="` + d + `"/>`
}

// solid fills a shape; inner subpaths cut holes (even-odd).
func solid(d string) string { return `<path fill-rule="evenodd" d="` + d + `"/>` }

func dot(cx, cy, r float64) string { return fmt.Sprintf(`<circle cx="%g" cy="%g" r="%g"/>`, cx, cy, r) }

// ring is a closed circular subpath, for cutting holes with solid().
func ring(cx, cy, r float64) string {
	return fmt.Sprintf("M%g %ga%g %g 0 1 0 %g 0a%g %g 0 1 0 %g 0z", cx-r, cy, r, r, 2*r, r, r, -2*r)
}

// catIcon is a category icon: its glyph and the colour of the disc behind it.
type catIcon struct {
	Label string
	Color string
	SVG   string
}

// categoryIcons are the icons a category can have; categories.icon stores the key.
var categoryIcons = map[string]catIcon{
	"cart": {"Cart", "#34b25e", solid("M6 5.5h14.6a.8.8 0 0 1 .78 1l-1.7 7a2 2 0 0 1-1.94 1.5H8.3z") +
		line("M2.5 3h2.3l2.7 12.5h10.2") + dot(9, 20, 1.8) + dot(17, 20, 1.8)},
	"utensils": {"Restaurant", "#f48525", solid("M5 2h1.3v5.5h1.1V2h1.3v5.5h1.1V2H11v7a2.5 2.5 0 0 1-2 2.45V21a1 1 0 0 1-2 0v-9.55A2.5 2.5 0 0 1 5 9z") +
		solid("M18.2 2c.5 0 .8.4.8.9V21a1 1 0 0 1-2 0v-6.5h-2a.5.5 0 0 1-.5-.5V9c0-3.5 1.6-6.4 3.7-7z")},
	"scooter": {"Delivery", "#e7423c", solid("M3.5 6h7a1 1 0 0 1 1 1v5.5a1 1 0 0 1-1 1h-7a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1z") +
		dot(6, 18.5, 2.6) + dot(18.5, 18.5, 2.6) + line("M9 18.5h6.5M14.5 4h2.6l1.4 14.5")},
	"car": {"Car", "#e9ae0c", solid("M7.5 4.5h9a2.5 2.5 0 0 1 2.3 1.6l1.7 4.4h.5a1 1 0 0 1 1 1V17a1 1 0 0 1-1 1h-1v1.5a1.5 1.5 0 0 1-3 0V18H7v1.5a1.5 1.5 0 0 1-3 0V18H3a1 1 0 0 1-1-1v-5.5a1 1 0 0 1 1-1h.5l1.7-4.4a2.5 2.5 0 0 1 2.3-1.6z" +
		"M6.4 10.5h11.2l-1.2-3.4a1 1 0 0 0-.94-.66H8.54a1 1 0 0 0-.94.66z" + ring(6.4, 14, 1.3) + ring(17.6, 14, 1.3))},
	"fuel": {"Fuel", "#9b7350", solid("M6 2h7a2 2 0 0 1 2 2v16h.5a1 1 0 0 1 0 2h-12a1 1 0 0 1 0-2H4V4a2 2 0 0 1 2-2zM6.5 5v4.5h6V5z") +
		line("M15 9h1.5a2 2 0 0 1 2 2v5.5a1.5 1.5 0 0 0 3 0V8l-2.5-2.5")},
	"bus": {"Bus", "#24aacc", solid("M8 2h8a4 4 0 0 1 4 4v11a2 2 0 0 1-1 1.73v1.77a1.5 1.5 0 0 1-3 0V19H8v1.5a1.5 1.5 0 0 1-3 0v-1.77A2 2 0 0 1 4 17V6a4 4 0 0 1 4-4z" +
		"M6.5 6.5v5h11v-5z" + ring(8.2, 15, 1.2) + ring(15.8, 15, 1.2))},
	"bulb": {"Light bulb", "#c1b61f", solid("M12 2a7 7 0 0 0-4 12.74V17a1 1 0 0 0 1 1h6a1 1 0 0 0 1-1v-2.26A7 7 0 0 0 12 2z") +
		solid("M9 19.5h6V21a1 1 0 0 1-1 1h-4a1 1 0 0 1-1-1z")},
	"wifi": {"Wi-Fi", "#5466de", `<path fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" d="M2 8.8a15 15 0 0 1 20 0M5.2 12.2a10.5 10.5 0 0 1 13.6 0M8.4 15.6a5.6 5.6 0 0 1 7.2 0"/>` + dot(12, 19.3, 1.9)},
	"home": {"Home", "#9d5ed4", solid("M11.3 2.6a1 1 0 0 1 1.4 0l8.6 8a1 1 0 0 1-.7 1.7h-1.1V20a2 2 0 0 1-2 2h-3v-6h-5v6h-3a2 2 0 0 1-2-2v-7.7H3.4a1 1 0 0 1-.7-1.7z")},
	"pill": {"Pill", "#e9496f", solid("M3.5 13.5l10-10a4.95 4.95 0 0 1 7 7l-10 10a4.95 4.95 0 0 1-7-7zM7.6 8.3l8.1 8.1 1.2-1.2-8.1-8.1z")},
	"bag":  {"Shopping bag", "#d449a6", solid("M4.6 7.5h14.8l-.95 12.6A2 2 0 0 1 16.46 22H7.54a2 2 0 0 1-1.99-1.9z") + line("M8.5 9.5V6.5a3.5 3.5 0 0 1 7 0v3")},
	"film": {"Ticket", "#816adc", solid("M4 5h16a2 2 0 0 1 2 2v2.6a2.5 2.5 0 0 0 0 4.8V17a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2v-2.6a2.5 2.5 0 0 0 0-4.8V7a2 2 0 0 1 2-2z" +
		"M14.2 6.5v2.2h1.6V6.5zM14.2 10.9v2.2h1.6v-2.2zM14.2 15.3v2.2h1.6v-2.2z")},
	"repeat": {"Repeat", "#2086f3", line("M17 2.5l3.5 3.5-3.5 3.5M3.5 11V10a4 4 0 0 1 4-4h13M7 21.5 3.5 18 7 14.5M20.5 13v1a4 4 0 0 1-4 4h-13")},
	"plane":  {"Plane", "#27a599", solid("M17.8 19.2 16 11l3.5-3.5C21 6 21.5 4 21 3c-1-.5-3 0-4.5 1.5L13 8 4.8 6.2c-.5-.1-.9.1-1.1.5l-.3.5c-.2.5-.1 1 .3 1.3L9 12l-2 3H4l-1 1 3 2 2 3 1-1v-3l3-2 3.5 5.3c.3.4.8.5 1.3.3l.5-.2c.4-.3.6-.7.5-1.2z")},
	"cap":    {"Graduation cap", "#619f38", solid("M12 3 1.5 8.5 12 14l10.5-5.5z") + solid("M5.5 11.4v4.6c0 1.5 3 3.5 6.5 3.5s6.5-2 6.5-3.5v-4.6L12 14.8z") + line("M21.5 9v5")},
	"gift": {"Gift", "#be55be", solid("M4 7h16a1 1 0 0 1 1 1v2.5a.5.5 0 0 1-.5.5h-17a.5.5 0 0 1-.5-.5V8a1 1 0 0 1 1-1zM11 7v4h2V7z") +
		solid("M4.5 12.5h15V20a2 2 0 0 1-2 2h-11a2 2 0 0 1-2-2zM11 12.5V22h2v-9.5z") +
		line("M12 7c-.8-2.6-3.3-4.3-4.6-3.2C6.2 4.9 8 7 12 7c4 0 5.8-2.1 4.6-3.2C15.3 2.7 12.8 4.4 12 7")},
	"percent":  {"Percent", "#7a8190", `<path fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" d="M19 5 5 19"/>` + dot(6.5, 6.5, 3) + dot(17.5, 17.5, 3)},
	"banknote": {"Banknote", "#25936a", solid("M4 5h16a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2z" + ring(12, 12, 2.8) + ring(5.8, 12, 1.1) + ring(18.2, 12, 1.1))},
	"arrows":   {"Arrows", "#656972", line("M8 3 4 7l4 4M4 7h16M16 21l4-4-4-4M20 17H4")},
	"briefcase": {"Briefcase", "#319b3f", solid("M4 7h16a2 2 0 0 1 2 2v3.2H2V9a2 2 0 0 1 2-2z") + solid("M2 13.8h20V19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2z") +
		line("M8.5 7V5.5a2 2 0 0 1 2-2h3a2 2 0 0 1 2 2V7")},
	"coins": {"Coins", "#29997f", `<ellipse cx="12" cy="6" rx="8" ry="3.2"/>` +
		solid("M4 8.9c0 1.8 3.6 3.2 8 3.2s8-1.4 8-3.2v2.8c0 1.8-3.6 3.2-8 3.2s-8-1.4-8-3.2z") +
		solid("M4 14.4c0 1.8 3.6 3.2 8 3.2s8-1.4 8-3.2v2.8c0 1.8-3.6 3.2-8 3.2s-8-1.4-8-3.2z")},
	"users": {"People", "#e47458", dot(9, 7.5, 3.6) + solid("M9 12.6a7 7 0 0 1 7 7v.9a.5.5 0 0 1-.5.5h-13a.5.5 0 0 1-.5-.5v-.9a7 7 0 0 1 7-7z") +
		dot(16.8, 7.8, 3) + solid("M17.6 12.9A6 6 0 0 1 22.5 18.8v1.7a.5.5 0 0 1-.5.5h-4.1v-1.4a8.5 8.5 0 0 0-2.7-6.2c.8-.4 1.6-.5 2.4-.5z")},
	"scissors": {"Scissors", "#b975d1", line("M20 4 8.12 15.88M14.47 14.48 20 20M8.12 8.12 12 12") +
		`<g fill="none" stroke="currentColor" stroke-width="2.6"><circle cx="6" cy="6" r="2.8"/><circle cx="6" cy="18" r="2.8"/></g>`},
	"landmark": {"Building with columns", "#9a855b", solid("M11.5 2.2a1 1 0 0 1 1 0l8.5 4.6a1 1 0 0 1 .5.9V9h-19V7.7a1 1 0 0 1 .5-.9z") +
		solid("M4.5 10.5h3v7.5h-3zM10.5 10.5h3v7.5h-3zM16.5 10.5h3v7.5h-3zM3 19.5h18a1 1 0 0 1 1 1V22H2v-1.5a1 1 0 0 1 1-1z")},
	"tag": {"Tag", "#6e7d91", solid("M3.5 2h7.4a2 2 0 0 1 1.4.6l9.1 9.1a2 2 0 0 1 0 2.8l-7.4 7.4a2 2 0 0 1-2.8 0L2.6 12.3A2 2 0 0 1 2 10.9V3.5A1.5 1.5 0 0 1 3.5 2z" + ring(7.2, 7.2, 1.7))},
	"paw": {"Paw", "#b67854", dot(5.6, 10, 2.1) + dot(9.4, 5.6, 2.1) + dot(14.6, 5.6, 2.1) + dot(18.4, 10, 2.1) +
		solid("M12 11c-3 0-6.5 4.2-6.5 7a2.5 2.5 0 0 0 3.2 2.4c1.2-.4 2.1-.6 3.3-.6s2.1.2 3.3.6A2.5 2.5 0 0 0 18.5 18c0-2.8-3.5-7-6.5-7z")},
	"dumbbell": {"Dumbbell", "#c43131", solid("M7.5 10.8h9v2.4h-9zM4.8 6.5h2.4a1.2 1.2 0 0 1 1.2 1.2v8.6a1.2 1.2 0 0 1-1.2 1.2H4.8a1.2 1.2 0 0 1-1.2-1.2V7.7a1.2 1.2 0 0 1 1.2-1.2zM16.8 6.5h2.4a1.2 1.2 0 0 1 1.2 1.2v8.6a1.2 1.2 0 0 1-1.2 1.2h-2.4a1.2 1.2 0 0 1-1.2-1.2V7.7a1.2 1.2 0 0 1 1.2-1.2zM1.5 9.5h1.6v5H1.5a.5.5 0 0 1-.5-.5v-4a.5.5 0 0 1 .5-.5zM20.9 9.5h1.6a.5.5 0 0 1 .5.5v4a.5.5 0 0 1-.5.5h-1.6z")},
	"baby":     {"Baby", "#e085a6", solid(ring(12, 13.5, 8)+ring(9.2, 12.8, 1.15)+ring(14.8, 12.8, 1.15)) + line("M12 5.5c0-1.6 1.4-2.8 2.8-2.3")},
	"shirt":    {"Clothes", "#8057c7", solid("M20.38 3.46 16 2a4 4 0 0 1-8 0L3.62 3.46a2 2 0 0 0-1.34 2.23l.58 3.47a1 1 0 0 0 .99.84H6v10c0 1.1.9 2 2 2h8a2 2 0 0 0 2-2V10h2.15a1 1 0 0 0 .99-.84l.58-3.47a2 2 0 0 0-1.34-2.23z")},
	"coffee":   {"Coffee", "#91603b", solid("M3 8h13v7a5 5 0 0 1-5 5H8a5 5 0 0 1-5-5z") + line("M16 10h1.5a2.5 2.5 0 0 1 0 5H16M7 2.5v2.5M11 2.5v2.5")},
	"wine":     {"Wine glass", "#a12b56", solid("M7 2h10l.9 6.2A6 6 0 0 1 12 15a6 6 0 0 1-5.9-6.8z") + line("M12 15v6M8 21.5h8")},
	"gamepad": {"Game controller", "#5447c2", solid("M7 6h10a5 5 0 0 1 4.9 6l-.9 4.4A3 3 0 0 1 16 17.5L14.5 16h-5L8 17.5a3 3 0 0 1-5-1.1L2.1 12A5 5 0 0 1 7 6z" +
		"M6.2 9.4v1.6H4.6v1.6h1.6v1.6h1.6v-1.6h1.6V11H7.8V9.4z" + ring(15.6, 10.4, 1.1) + ring(17.8, 12.8, 1.1))},
	"music":  {"Music", "#dd3c92", dot(6.5, 18, 3) + dot(17.5, 16, 3) + solid("M9.5 5.6 21.5 3V16h-2V6.4l-8 1.7V18h-2z")},
	"book":   {"Book", "#3f833f", solid("M6 2h13a1 1 0 0 1 1 1v15H6.5A2.5 2.5 0 0 0 4 20.5V4a2 2 0 0 1 2-2z") + solid("M6.5 19.5H20V22H6.5a1.25 1.25 0 0 1 0-2.5z")},
	"laptop": {"Laptop", "#3d5ab8", solid("M6 3h12a2 2 0 0 1 2 2v10H4V5a2 2 0 0 1 2-2z") + solid("M1.5 17h21v1a2 2 0 0 1-2 2h-17a2 2 0 0 1-2-2z")},
	"wrench": {"Wrench", "#67737e", solid("M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z")},
	"shield": {"Shield", "#2075b6", solid("M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z")},
	"heart":  {"Heart", "#da2f40", solid("M20.84 4.61a5.5 5.5 0 0 0-7.78 0L12 5.67l-1.06-1.06a5.5 5.5 0 0 0-7.78 7.78l1.06 1.06L12 21.23l7.78-7.78 1.06-1.06a5.5 5.5 0 0 0 0-7.78z")},
	"phone":  {"Phone", "#3771be", solid("M8 1.5h8a2.5 2.5 0 0 1 2.5 2.5v16a2.5 2.5 0 0 1-2.5 2.5H8A2.5 2.5 0 0 1 5.5 20V4A2.5 2.5 0 0 1 8 1.5zM10 18.4v1.4h4v-1.4z")},
	"globe":  {"Globe", "#2b89ab", `<g fill="none" stroke="currentColor" stroke-width="2.2"><circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18"/></g>`},
	"piggy":  {"Piggy bank", "#e17099", solid("M19 9.5c-.5-2.5-3.5-4.5-7-4.5-4.4 0-8 2.7-8 6 0 1.8 1 3.4 2.6 4.5L7 19h3l.5-1.5c.5.1 1 .1 1.5.1s1 0 1.5-.1L14 19h3l.6-2.5c.9-.6 1.6-1.4 2-2.5H21v-4z"+ring(16, 10.8, 1)) + line("M8.5 5.6 7.5 3")},
	"card":   {"Card", "#4659b9", solid("M4 5h16a2 2 0 0 1 2 2v1.5H2V7a2 2 0 0 1 2-2zM2 11h20v6a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2zM5 15v1.6h5V15z")},
	"trend":  {"Rising chart", "#339966", line("m2.5 17 6-6 4 4 9-9M15.5 6h6v6")},
	"building": {"Building", "#5a6272", solid("M6 2h12a2 2 0 0 1 2 2v18h-5.5v-4h-5v4H4V4a2 2 0 0 1 2-2z" +
		"M7.5 5.5v2h2v-2zM11 5.5v2h2v-2zM14.5 5.5v2h2v-2zM7.5 9.5v2h2v-2zM11 9.5v2h2v-2zM14.5 9.5v2h2v-2zM7.5 13.5v2h2v-2zM11 13.5v2h2v-2zM14.5 13.5v2h2v-2z")},
	"leaf":     {"Leaf", "#4fa33e", solid("M11 20A7 7 0 0 1 9.8 6.1C15.5 5 17 4.48 19 2c1 2 2 4.18 2 8 0 5.5-4.78 10-10 10z") + line("M2.5 21.5c0-3 1.8-5.4 5-6C10 15 12 13.5 13 12")},
	"sun":      {"Sun", "#f3a216", dot(12, 12, 4.5) + line("M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41")},
	"umbrella": {"Umbrella", "#3555b6", solid("M22 12.5H2a10 10 0 0 1 20 0z") + line("M12 12.5V19a2 2 0 0 0 4 0M12 2v.5")},
	"star":     {"Star", "#ecb913", solid("M12 2l3.09 6.26L22 9.27l-5 4.87 1.18 6.88L12 17.77l-6.18 3.25L7 14.14 2 9.27l6.91-1.01z")},
	"box":      {"Parcel", "#a6763f", solid("M12 2.6 20.6 7 12 11.4 3.4 7z") + solid("M2.8 8.7l8.3 4.3V21.4l-8.3-4.3z") + solid("M21.2 8.7l-8.3 4.3V21.4l8.3-4.3z")},
	"return":   {"Money back", "#3c9c8c", line("M9 14.5 4 9.5l5-5M4 9.5h10.5a5.5 5.5 0 0 1 0 11H10")},
	"flag":     {"Flag", "#d0573c", solid("M5 2.5a1 1 0 0 1 1 1V4h11.6a1 1 0 0 1 .82 1.57L16 9l2.42 3.43A1 1 0 0 1 17.6 14H6v7a1 1 0 0 1-2 0V3.5a1 1 0 0 1 1-1z")},
}

// uncategorized is drawn for transactions without a category.
var uncategorized = catIcon{"Uncategorized", "#6f737b",
	`<path fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round" d="M8.6 8.6a3.5 3.5 0 0 1 6.8 1.2c0 2.3-3.4 3-3.4 4.7"/>` + dot(12, 18.6, 1.5)}

// uiIcons are the interface glyphs (navigation, buttons, hints).
var uiIcons = map[string]string{
	"menu":          solid("M4 5h16a1.2 1.2 0 0 1 0 2.4H4A1.2 1.2 0 0 1 4 5zM4 10.8h16a1.2 1.2 0 0 1 0 2.4H4a1.2 1.2 0 0 1 0-2.4zM4 16.6h16a1.2 1.2 0 0 1 0 2.4H4a1.2 1.2 0 0 1 0-2.4z"),
	"x":             line("M18 6 6 18M6 6l12 12"),
	"overview":      solid("M5 3h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2zM15 3h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2zM5 13h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4a2 2 0 0 1 2-2zM15 13h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2v-4a2 2 0 0 1 2-2z"),
	"receipt":       solid("M5 2.5h14a1 1 0 0 1 1 1V21l-2.6-1.6L15 21l-3-1.6L9 21l-2.4-1.6L4 21V3.5a1 1 0 0 1 1-1zM8 7v1.8h8V7zM8 11v1.8h8V11zM8 15v1.8h5V15z"),
	"trends":        solid("M4.5 13h3a1 1 0 0 1 1 1v7h-5v-7a1 1 0 0 1 1-1zM10.5 8h3a1 1 0 0 1 1 1v12h-5V9a1 1 0 0 1 1-1zM16.5 3h3a1 1 0 0 1 1 1v17h-5V4a1 1 0 0 1 1-1z"),
	"wallet":        solid("M6 4h11a2 2 0 0 1 2 2v1H6.5a.75.75 0 0 0 0 1.5H20a1 1 0 0 1 1 1V18a3 3 0 0 1-3 3H6a3 3 0 0 1-3-3V7a3 3 0 0 1 3-3z" + ring(16.5, 14, 1.6)),
	"target":        solid(ring(12, 12, 9.5) + ring(12, 12, 6.5) + ring(12, 12, 3.5)),
	"repeat":        line("M17 2.5l3.5 3.5-3.5 3.5M3.5 11V10a4 4 0 0 1 4-4h13M7 21.5 3.5 18 7 14.5M20.5 13v1a4 4 0 0 1-4 4h-13"),
	"upload":        solid("M3 14h4.5l1.5 2.5h6l1.5-2.5H21v5a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z") + line("M12 3v8.5M8 6.5 12 2.8l4 3.7"),
	"sliders":       line("M3 7h18M3 17h18") + dot(8.5, 7, 3) + dot(15.5, 17, 3),
	"pulse":         line("M2.5 12h4l2.5-6.5 5 13 2.5-6.5h5"),
	"settings":      solid("M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.68 15a1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06A1.65 1.65 0 0 0 9 4.68a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" + ring(12, 12, 3)),
	"logout":        solid("M6 2h7a2 2 0 0 1 2 2v3h-2.2V4.2H6.2v15.6h6.6V17H15v3a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2z") + line("M10 12h11M17.5 8.5 21 12l-3.5 3.5"),
	"chevron-down":  line("m6 9 6 6 6-6"),
	"chevron-up":    line("m18 15-6-6-6 6"),
	"chevron-left":  line("m15 18-6-6 6-6"),
	"chevron-right": line("m9 18 6-6-6-6"),
	"search":        `<path fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" d="M10.5 3.5a7 7 0 1 0 0 14 7 7 0 0 0 0-14zM20.5 20.5l-4.6-4.6"/>`,
	"check":         `<path fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round" d="M20 6 9 17l-5-5"/>`,
	"plus":          `<path fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" d="M12 5v14M5 12h14"/>`,
	"trash":         solid("M9 2h6a1 1 0 0 1 1 1v1h4a1 1 0 1 1 0 2H4a1 1 0 0 1 0-2h4V3a1 1 0 0 1 1-1z") + solid("M5.5 7.5h13l-1 12.7A2 2 0 0 1 15.5 22h-7a2 2 0 0 1-2-1.8z"),
	"pencil":        solid("M16.6 2.8a2.2 2.2 0 0 1 3.1 0l1.5 1.5a2.2 2.2 0 0 1 0 3.1L9.4 19.2 3 21l1.8-6.4z"),
	"calendar":      solid("M7 2a1 1 0 0 1 1 1v1h8V3a1 1 0 1 1 2 0v1h1a3 3 0 0 1 3 3v12a3 3 0 0 1-3 3H5a3 3 0 0 1-3-3V7a3 3 0 0 1 3-3h1V3a1 1 0 0 1 1-1zM4.2 10v9a.8.8 0 0 0 .8.8h14a.8.8 0 0 0 .8-.8v-9z"),
	"filter":        solid("M4.5 3h15a1.5 1.5 0 0 1 1.1 2.5L14 13v6.2a1 1 0 0 1-.55.9l-2 1A1 1 0 0 1 10 20.2V13L3.4 5.5A1.5 1.5 0 0 1 4.5 3z"),
	"sparkles":      solid("M11 2.5l1.9 5.1L18 9.5l-5.1 1.9L11 16.5l-1.9-5.1L4 9.5l5.1-1.9zM18.5 14.5l.9 2.4 2.4.9-2.4.9-.9 2.4-.9-2.4-2.4-.9 2.4-.9z"),
	"note":          solid("M6 2h8l6 6v12a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2zM8 12v1.8h8V12zM8 16v1.8h5V16z"),
	"alert":         solid("M10.3 3.4a2 2 0 0 1 3.4 0l8.4 14.6A2 2 0 0 1 20.4 21H3.6a2 2 0 0 1-1.7-3zM11 8.5v5.5h2V8.5z" + ring(12, 17.2, 1.2)),
	"info":          solid(ring(12, 12, 10) + "M11 10.5V17h2v-6.5z" + ring(12, 7.6, 1.25)),
	"arrow-right":   line("M5 12h14M13 6l6 6-6 6"),
	"arrow-left":    line("M19 12H5M11 18l-6-6 6-6"),
	"landmark":      solid("M11.5 2.2a1 1 0 0 1 1 0l8.5 4.6a1 1 0 0 1 .5.9V9h-19V7.7a1 1 0 0 1 .5-.9zM4.5 10.5h3v7.5h-3zM10.5 10.5h3v7.5h-3zM16.5 10.5h3v7.5h-3zM3 19.5h18a1 1 0 0 1 1 1V22H2v-1.5a1 1 0 0 1 1-1z"),
	"lock":          solid("M6 10.5h12a2 2 0 0 1 2 2V20a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2v-7.5a2 2 0 0 1 2-2z") + line("M8 10.5V7a4 4 0 0 1 8 0v3.5"),
	"refresh":       line("M20.5 12a8.5 8.5 0 0 1-14.6 5.9L3.5 15.5M3.5 20.5v-5h5M3.5 12a8.5 8.5 0 0 1 14.6-5.9l2.4 2.4M20.5 3.5v5h-5"),
	"file":          solid("M6 2h8l6 6v12a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2z"),
	"more":          dot(5, 12, 2) + dot(12, 12, 2) + dot(19, 12, 2),
	"arrows":        line("M8 3 4 7l4 4M4 7h16M16 21l4-4-4-4M20 17H4"),
	"tag":           solid("M3.5 2h7.4a2 2 0 0 1 1.4.6l9.1 9.1a2 2 0 0 1 0 2.8l-7.4 7.4a2 2 0 0 1-2.8 0L2.6 12.3A2 2 0 0 1 2 10.9V3.5A1.5 1.5 0 0 1 3.5 2z" + ring(7.2, 7.2, 1.7)),
	"users": dot(9, 7.5, 3.6) + solid("M9 12.6a7 7 0 0 1 7 7v.9a.5.5 0 0 1-.5.5h-13a.5.5 0 0 1-.5-.5v-.9a7 7 0 0 1 7-7z") +
		dot(16.8, 7.8, 3) + solid("M17.6 12.9A6 6 0 0 1 22.5 18.8v1.7a.5.5 0 0 1-.5.5h-4.1v-1.4a8.5 8.5 0 0 0-2.7-6.2c.8-.4 1.6-.5 2.4-.5z"),
	"flag":     solid("M5 2.5a1 1 0 0 1 1 1V4h11.6a1 1 0 0 1 .82 1.57L16 9l2.42 3.43A1 1 0 0 1 17.6 14H6v7a1 1 0 0 1-2 0V3.5a1 1 0 0 1 1-1z"),
	"banknote": solid("M4 5h16a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2z" + ring(12, 12, 2.8) + ring(5.8, 12, 1.1) + ring(18.2, 12, 1.1)),
	"printer":  solid("M7 2h10a1 1 0 0 1 1 1v4H6V3a1 1 0 0 1 1-1zM5 8.5h14a3 3 0 0 1 3 3V17a1 1 0 0 1-1 1h-3v-3.5H6V18H3a1 1 0 0 1-1-1v-5.5a3 3 0 0 1 3-3z") + solid("M7.5 16h9v5a1 1 0 0 1-1 1h-7a1 1 0 0 1-1-1z"),
	"return":   line("M9 14.5 4 9.5l5-5M4 9.5h10.5a5.5 5.5 0 0 1 0 11H10"),
	"hash":     line("M9.5 3.5 7.5 20.5M16.5 3.5l-2 17M4.5 8.5h16M3.5 15.5h16"),
	"split":    line("M12 21.5V13L5.5 6.5M12 13l6.5-6.5M5 12V6h6M19 12V6h-6"),
	"merge":    line("M6 3v4.5a4.5 4.5 0 0 0 4.5 4.5H18M6 21v-4.5A4.5 4.5 0 0 1 10.5 12M14.5 8l4 4-4 4"),
	"palette": solid("M12 2C6.5 2 2 6.2 2 11.5S6.5 21 12 21c1.2 0 2-.8 2-1.9 0-.5-.2-.9-.5-1.3-.3-.4-.5-.8-.5-1.3 0-1.1.9-1.9 2-1.9h2.3c2.6 0 4.7-2.1 4.7-4.7C22 5.6 17.5 2 12 2z" +
		ring(7, 11.5, 1.6) + ring(9.6, 7.2, 1.6) + ring(14.6, 7.2, 1.6) + ring(17.4, 11, 1.6)),
	"phone": solid("M8 1.5h8a2.5 2.5 0 0 1 2.5 2.5v16a2.5 2.5 0 0 1-2.5 2.5H8A2.5 2.5 0 0 1 5.5 20V4A2.5 2.5 0 0 1 8 1.5zM10 18.4v1.4h4v-1.4z"),
}

// iconChoices lists category icons for the picker, alphabetically by label.
func iconChoices() []iconChoice {
	out := make([]iconChoice, 0, len(categoryIcons))
	for k, ic := range categoryIcons {
		out = append(out, iconChoice{Key: k, Label: ic.Label})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}

type iconChoice struct{ Key, Label string }

// lookupIcon returns a category icon (a stored value: a key, maybe with a
// colour picked for it), falling back to the tag for unknown keys (e.g. emoji
// typed before icons existed) and to "?" for none.
func lookupIcon(stored string) catIcon {
	key, color := store.SplitIcon(stored)
	if key == "" {
		return uncategorized
	}
	ic, ok := categoryIcons[key]
	if !ok {
		ic = categoryIcons["tag"]
	}
	if hexColor.MatchString(color) {
		ic.Color = color
	}
	return ic
}

// iconID is the sprite id of a category icon (without the "c-" prefix).
func iconID(stored string) string {
	key, _ := store.SplitIcon(stored)
	if key == "" {
		return "none"
	}
	if _, ok := categoryIcons[key]; ok {
		return key
	}
	return "tag"
}

var (
	spriteOnce sync.Once
	sprite     []byte
	spriteURL  string
)

func buildSprite() {
	spriteOnce.Do(func() {
		var b strings.Builder
		b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg">`)
		keys := make([]string, 0, len(uiIcons)+len(categoryIcons))
		for k := range uiIcons {
			keys = append(keys, "i-"+k)
		}
		for k := range categoryIcons {
			keys = append(keys, "c-"+k)
		}
		sort.Strings(keys)
		for _, id := range keys {
			body := uiIcons[strings.TrimPrefix(id, "i-")]
			if strings.HasPrefix(id, "c-") {
				body = categoryIcons[id[2:]].SVG
			}
			fmt.Fprintf(&b, `<symbol id="%s" viewBox="0 0 24 24">%s</symbol>`, id, body)
		}
		fmt.Fprintf(&b, `<symbol id="c-none" viewBox="0 0 24 24">%s</symbol>`, uncategorized.SVG)
		b.WriteString(`</svg>`)
		sprite = []byte(b.String())
		sum := sha256.Sum256(sprite)
		spriteURL = "/static/icons.svg?v=" + hex.EncodeToString(sum[:4])
	})
}

func (s *Server) iconSprite(w http.ResponseWriter, r *http.Request) {
	buildSprite()
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Write(sprite)
}

// uiIcon draws an interface glyph.
func uiIcon(name string) template.HTML {
	buildSprite()
	return template.HTML(`<svg class="ico" aria-hidden="true"><use href="` + spriteURL + `#i-` + template.HTMLEscapeString(name) + `"></use></svg>`)
}

// categoryBadge draws a category icon on its coloured disc ("" = uncategorized).
func categoryBadge(key string) template.HTML {
	buildSprite()
	return template.HTML(`<span class="cat-ico" style="--c:` + lookupIcon(key).Color + `" aria-hidden="true"><svg class="ico"><use href="` +
		spriteURL + `#c-` + iconID(key) + `"></use></svg></span>`)
}

// iconAttrs are the data attributes the custom dropdown reads to draw an
// option's icon.
func iconAttrs(key string) template.HTMLAttr {
	return template.HTMLAttr(`data-icon="` + iconID(key) + `" data-color="` + lookupIcon(key).Color + `"`)
}

// categoryColor is the colour charts use for a category.
func categoryColor(key string) string { return lookupIcon(key).Color }
