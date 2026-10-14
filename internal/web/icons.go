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
)

// Icons are line drawings on a 24×24 grid, served as one SVG sprite
// (/static/icons.svg) and drawn with <use>. Stroke and colour come from CSS.
// Several shapes follow Feather Icons (MIT, © 2013-2017 Cole Bemis) and
// Lucide (ISC, © Lucide Contributors).

// catIcon is a category icon: its glyph and the colour of the disc behind it.
type catIcon struct {
	Label string
	Color string
	Dark  bool // dark glyph on a light disc
	SVG   string
}

// categoryIcons are the icons a category can have; categories.icon stores the key.
var categoryIcons = map[string]catIcon{
	"cart":      {"Cart", "#30a46c", false, `<circle cx="9" cy="20" r="1.5"/><circle cx="18" cy="20" r="1.5"/><path d="M2 3h3l2.7 12.4a2 2 0 0 0 2 1.6h8.6a2 2 0 0 0 2-1.5L22 8H6"/>`},
	"utensils":  {"Restaurant", "#f76b15", false, `<path d="M3 2v7c0 1.1.9 2 2 2h4a2 2 0 0 0 2-2V2"/><path d="M7 2v20"/><path d="M21 15V2a5 5 0 0 0-5 5v6c0 1.1.9 2 2 2h3zm0 0v7"/>`},
	"scooter":   {"Delivery", "#e5484d", false, `<rect x="3" y="7" width="7" height="6" rx="1"/><path d="M6.5 13v2.5"/><circle cx="6" cy="18" r="2.5"/><circle cx="18" cy="18" r="2.5"/><path d="M8.5 18h7"/><path d="M14 4h3l1 14"/>`},
	"car":       {"Car", "#f5c400", true, `<path d="M5 17H3v-5l2-5h14l2 5v5h-2"/><path d="M3 12h18"/><circle cx="7.5" cy="17" r="2"/><circle cx="16.5" cy="17" r="2"/><path d="M9.5 17h5"/>`},
	"fuel":      {"Fuel", "#a07553", false, `<path d="M3 22h12"/><path d="M4 22V4a2 2 0 0 1 2-2h7a2 2 0 0 1 2 2v18"/><path d="M4 10h11"/><path d="M15 13h2a2 2 0 0 1 2 2v3a1.5 1.5 0 0 0 3 0V9l-3-3"/>`},
	"bus":       {"Bus", "#05a2c2", false, `<rect x="4" y="3" width="16" height="15" rx="3"/><path d="M4 11h16"/><path d="M6 18v2M18 18v2"/><path d="M8 14.5h.01M16 14.5h.01"/>`},
	"bulb":      {"Light bulb", "#ffb224", true, `<path d="M9 18h6M10 22h4"/><path d="M12 2a7 7 0 0 0-4 12.7c.6.5 1 1.3 1 2.1V18h6v-1.2c0-.8.4-1.6 1-2.1A7 7 0 0 0 12 2z"/>`},
	"wifi":      {"Wi-Fi", "#3e63dd", false, `<path d="M5 12.55a11 11 0 0 1 14.08 0"/><path d="M1.42 9a16 16 0 0 1 21.16 0"/><path d="M8.53 16.11a6 6 0 0 1 6.95 0"/><path d="M12 20h.01"/>`},
	"home":      {"Home", "#6e56cf", false, `<path d="M3 10.5 12 3l9 7.5V20a1 1 0 0 1-1 1h-5v-6h-6v6H4a1 1 0 0 1-1-1z"/>`},
	"pill":      {"Pill", "#12a594", false, `<path d="m10.5 20.5 10-10a4.95 4.95 0 1 0-7-7l-10 10a4.95 4.95 0 1 0 7 7z"/><path d="m8.5 8.5 7 7"/>`},
	"bag":       {"Shopping bag", "#d6409f", false, `<path d="M6 2 3 6v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2V6l-3-4z"/><path d="M3 6h18"/><path d="M16 10a4 4 0 0 1-8 0"/>`},
	"film":      {"Film", "#ab4aba", false, `<rect x="2" y="2" width="20" height="20" rx="2.2"/><path d="M7 2v20M17 2v20M2 12h20M2 7h5M2 17h5M17 17h5M17 7h5"/>`},
	"repeat":    {"Repeat", "#0091ff", false, `<path d="m17 2 4 4-4 4"/><path d="M3 11v-1a4 4 0 0 1 4-4h14"/><path d="m7 22-4-4 4-4"/><path d="M21 13v1a4 4 0 0 1-4 4H3"/>`},
	"plane":     {"Plane", "#5eb1ef", true, `<path d="M17.8 19.2 16 11l3.5-3.5C21 6 21.5 4 21 3c-1-.5-3 0-4.5 1.5L13 8 4.8 6.2c-.5-.1-.9.1-1.1.5l-.3.5c-.2.5-.1 1 .3 1.3L9 12l-2 3H4l-1 1 3 2 2 3 1-1v-3l3-2 3.5 5.3c.3.4.8.5 1.3.3l.5-.2c.4-.3.6-.7.5-1.2z"/>`},
	"cap":       {"Graduation cap", "#8da4ef", true, `<path d="M22 10 12 5 2 10l10 5 10-5z"/><path d="M6 12v5c3 2 9 2 12 0v-5"/><path d="M22 10v6"/>`},
	"gift":      {"Gift", "#e54666", false, `<rect x="3" y="8" width="18" height="4" rx="1"/><path d="M12 8v13"/><path d="M19 12v7a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2v-7"/><path d="M7.5 8a2.5 2.5 0 0 1 0-5C9.5 3 12 5.5 12 8c0-2.5 2.5-5 4.5-5a2.5 2.5 0 0 1 0 5"/>`},
	"percent":   {"Percent", "#8b8d98", false, `<path d="M19 5 5 19"/><circle cx="6.5" cy="6.5" r="2.5"/><circle cx="17.5" cy="17.5" r="2.5"/>`},
	"banknote":  {"Banknote", "#99d52a", true, `<rect x="2" y="6" width="20" height="12" rx="2"/><circle cx="12" cy="12" r="2.5"/><path d="M6 12h.01M18 12h.01"/>`},
	"arrows":    {"Arrows", "#6f6e77", false, `<path d="M8 3 4 7l4 4"/><path d="M4 7h16"/><path d="m16 21 4-4-4-4"/><path d="M20 17H4"/>`},
	"briefcase": {"Briefcase", "#46a758", false, `<rect x="2" y="7" width="20" height="14" rx="2"/><path d="M16 7V5a2 2 0 0 0-2-2h-4a2 2 0 0 0-2 2v2"/><path d="M2 13h20"/>`},
	"coins":     {"Coins", "#29a383", false, `<circle cx="8" cy="8" r="6"/><path d="M18.09 10.37A6 6 0 1 1 10.34 18"/><path d="M7 6h1v4"/><path d="m16.71 13.88.7.71-2.82 2.82"/>`},
	"users":     {"People", "#ff977d", true, `<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75"/>`},
	"scissors":  {"Scissors", "#e796f3", true, `<circle cx="6" cy="6" r="3"/><circle cx="6" cy="18" r="3"/><path d="M20 4 8.12 15.88M14.47 14.48 20 20M8.12 8.12 12 12"/>`},
	"landmark":  {"Building with columns", "#978365", false, `<path d="M3 22h18"/><path d="M6 18v-7M10 18v-7M14 18v-7M18 18v-7"/><path d="M12 2 20 7H4z"/>`},
	"tag":       {"Tag", "#7c8a9a", false, `<path d="M20.6 13.4 13.4 20.6a2 2 0 0 1-2.8 0L2 12V2h10l8.6 8.6a2 2 0 0 1 0 2.8z"/><path d="M7 7h.01"/>`},
	"paw":       {"Paw", "#c2a499", true, `<circle cx="11" cy="4" r="2"/><circle cx="18" cy="8" r="2"/><circle cx="20" cy="16" r="2"/><path d="M9 10a5 5 0 0 1 5 5v3.5a3.5 3.5 0 0 1-6.84 1.05Q6.52 17.48 4.46 16.84A3.5 3.5 0 0 1 5.5 10z"/>`},
	"dumbbell":  {"Dumbbell", "#ec5d5e", false, `<path d="M6.5 6.5v11M17.5 6.5v11M3 9v6M21 9v6M6.5 12h11"/>`},
	"baby":      {"Baby", "#f3a8c5", true, `<circle cx="12" cy="13" r="8"/><path d="M9.5 12h.01M14.5 12h.01M10 16c.6.4 1.2.6 2 .6s1.4-.2 2-.6"/><path d="M12 5a2 2 0 1 1 2-2"/>`},
	"shirt":     {"Clothes", "#9e8cfc", false, `<path d="M20.38 3.46 16 2a4 4 0 0 1-8 0L3.62 3.46a2 2 0 0 0-1.34 2.23l.58 3.47a1 1 0 0 0 .99.84H6v10c0 1.1.9 2 2 2h8a2 2 0 0 0 2-2V10h2.15a1 1 0 0 0 .99-.84l.58-3.47a2 2 0 0 0-1.34-2.23z"/>`},
	"coffee":    {"Coffee", "#ad7f58", false, `<path d="M17 8h1a4 4 0 1 1 0 8h-1"/><path d="M3 8h14v9a4 4 0 0 1-4 4H7a4 4 0 0 1-4-4z"/><path d="M6 2v2M10 2v2M14 2v2"/>`},
	"wine":      {"Wine glass", "#b8336a", false, `<path d="M8 22h8M12 15v7"/><path d="M7 2h10l1 6a6 6 0 0 1-12 0z"/>`},
	"gamepad":   {"Game controller", "#7d66d9", false, `<rect x="2" y="6" width="20" height="12" rx="4"/><path d="M6 12h4M8 10v4M15 13h.01M18 11h.01"/>`},
	"music":     {"Music", "#e93d82", false, `<path d="M9 18V5l12-2v13"/><circle cx="6" cy="18" r="3"/><circle cx="18" cy="16" r="3"/>`},
	"book":      {"Book", "#3d9a50", false, `<path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20"/><path d="M6.5 2H20v20H6.5A2.5 2.5 0 0 1 4 19.5v-15A2.5 2.5 0 0 1 6.5 2z"/>`},
	"laptop":    {"Laptop", "#5b5bd6", false, `<rect x="4" y="4" width="16" height="11" rx="1.5"/><path d="M2 19h20"/>`},
	"wrench":    {"Wrench", "#8e8c99", false, `<path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z"/>`},
	"shield":    {"Shield", "#0d74ce", false, `<path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z"/>`},
	"heart":     {"Heart", "#dc3e42", false, `<path d="M20.84 4.61a5.5 5.5 0 0 0-7.78 0L12 5.67l-1.06-1.06a5.5 5.5 0 0 0-7.78 7.78l1.06 1.06L12 21.23l7.78-7.78 1.06-1.06a5.5 5.5 0 0 0 0-7.78z"/>`},
	"phone":     {"Phone", "#2870bd", false, `<rect x="6" y="2" width="12" height="20" rx="2.5"/><path d="M11 18h2"/>`},
	"globe":     {"Globe", "#0797b9", false, `<circle cx="12" cy="12" r="9"/><path d="M3 12h18"/><path d="M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18"/>`},
	"piggy":     {"Piggy bank", "#f17da6", true, `<path d="M19 9.5c-.5-2.5-3.5-4.5-7-4.5-4.4 0-8 2.7-8 6 0 1.8 1 3.4 2.6 4.5L7 19h3l.5-1.5c.5.1 1 .1 1.5.1s1 0 1.5-.1L14 19h3l.6-2.5c.9-.6 1.6-1.4 2-2.5H21v-4z"/><path d="M8 5.5 7 3"/><path d="M16 11h.01"/>`},
	"card":      {"Card", "#4c5fd5", false, `<rect x="2" y="5" width="20" height="14" rx="2"/><path d="M2 10h20"/>`},
	"trend":     {"Rising chart", "#2b9a66", false, `<path d="m22 7-8.5 8.5-5-5L2 17"/><path d="M16 7h6v6"/>`},
	"building":  {"Building", "#7b7f8c", false, `<rect x="4" y="2" width="16" height="20" rx="2"/><path d="M9 22v-4h6v4"/><path d="M8 6h.01M12 6h.01M16 6h.01M8 10h.01M12 10h.01M16 10h.01M8 14h.01M12 14h.01M16 14h.01"/>`},
	"leaf":      {"Leaf", "#5bb98b", true, `<path d="M11 20A7 7 0 0 1 9.8 6.1C15.5 5 17 4.48 19 2c1 2 2 4.18 2 8 0 5.5-4.78 10-10 10z"/><path d="M2 21c0-3 1.85-5.36 5.08-6C9.5 14.52 12 13 13 12"/>`},
	"sun":       {"Sun", "#ffa057", true, `<circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41"/>`},
	"umbrella":  {"Umbrella", "#3a5bc7", false, `<path d="M22 12a10.06 10.06 0 0 0-20 0z"/><path d="M12 12v8a2 2 0 0 0 4 0"/><path d="M12 2v1"/>`},
	"star":      {"Star", "#e2a336", true, `<path d="M12 2l3.09 6.26L22 9.27l-5 4.87 1.18 6.88L12 17.77l-6.18 3.25L7 14.14 2 9.27l6.91-1.01z"/>`},
	"box":       {"Parcel", "#b08a5a", false, `<path d="M21 8 12 3 3 8v8l9 5 9-5z"/><path d="m3 8 9 5 9-5M12 13v8"/>`},
}

// uncategorized is drawn for transactions without a category.
var uncategorized = catIcon{"Uncategorized", "#5f646d", false, `<circle cx="12" cy="12" r="9"/><path d="M9.1 9a3 3 0 0 1 5.8 1c0 2-3 3-3 3"/><path d="M12 17h.01"/>`}

// uiIcons are the interface glyphs (navigation, buttons, hints).
var uiIcons = map[string]string{
	"menu":          `<path d="M4 6h16M4 12h16M4 18h16"/>`,
	"x":             `<path d="M18 6 6 18M6 6l12 12"/>`,
	"overview":      `<rect x="3" y="3" width="7" height="9" rx="1.5"/><rect x="14" y="3" width="7" height="5" rx="1.5"/><rect x="14" y="12" width="7" height="9" rx="1.5"/><rect x="3" y="16" width="7" height="5" rx="1.5"/>`,
	"receipt":       `<path d="M5 3h14v18l-3-2-2 2-2-2-2 2-2-2-3 2z"/><path d="M9 8h6M9 12h6M9 16h3"/>`,
	"trends":        `<path d="M3 3v18h18"/><path d="m7 15 4-4 3 3 5-6"/>`,
	"wallet":        `<path d="M20 7V6a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h13a2 2 0 0 0 2-2v-1"/><path d="M22 10h-5a2 2 0 0 0 0 4h5z"/>`,
	"target":        `<circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="5"/><circle cx="12" cy="12" r="1"/>`,
	"repeat":        `<path d="m17 2 4 4-4 4"/><path d="M3 11v-1a4 4 0 0 1 4-4h14"/><path d="m7 22-4-4 4-4"/><path d="M21 13v1a4 4 0 0 1-4 4H3"/>`,
	"upload":        `<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m17 8-5-5-5 5"/><path d="M12 3v12"/>`,
	"sliders":       `<path d="M4 21v-7M4 10V3M12 21v-9M12 8V3M20 21v-5M20 12V3M1 14h6M9 8h6M17 16h6"/>`,
	"pulse":         `<path d="M22 12h-4l-3 9L9 3l-3 9H2"/>`,
	"settings":      `<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.68 15a1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06A1.65 1.65 0 0 0 9 4.68a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/>`,
	"logout":        `<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"/><path d="m16 17 5-5-5-5"/><path d="M21 12H9"/>`,
	"chevron-down":  `<path d="m6 9 6 6 6-6"/>`,
	"chevron-up":    `<path d="m18 15-6-6-6 6"/>`,
	"chevron-left":  `<path d="m15 18-6-6 6-6"/>`,
	"chevron-right": `<path d="m9 18 6-6-6-6"/>`,
	"search":        `<circle cx="11" cy="11" r="7"/><path d="m21 21-4.3-4.3"/>`,
	"check":         `<path d="M20 6 9 17l-5-5"/>`,
	"plus":          `<path d="M12 5v14M5 12h14"/>`,
	"trash":         `<path d="M3 6h18"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/><path d="M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"/>`,
	"pencil":        `<path d="M17 3a2.85 2.85 0 1 1 4 4L7.5 20.5 2 22l1.5-5.5z"/>`,
	"calendar":      `<rect x="3" y="4" width="18" height="18" rx="2"/><path d="M16 2v4M8 2v4M3 10h18"/>`,
	"filter":        `<path d="M22 3H2l8 9.46V19l4 2v-8.54z"/>`,
	"sparkles":      `<path d="M12 3l1.9 5.1L19 10l-5.1 1.9L12 17l-1.9-5.1L5 10l5.1-1.9z"/><path d="M19 15l.8 2.2L22 18l-2.2.8L19 21l-.8-2.2L16 18l2.2-.8z"/>`,
	"note":          `<path d="M14 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9z"/><path d="M14 3v6h6"/><path d="M8 13h8M8 17h5"/>`,
	"alert":         `<path d="M10.3 3.9 1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z"/><path d="M12 9v4M12 17h.01"/>`,
	"info":          `<circle cx="12" cy="12" r="9"/><path d="M12 16v-4M12 8h.01"/>`,
	"arrow-right":   `<path d="M5 12h14M12 5l7 7-7 7"/>`,
	"arrow-left":    `<path d="M19 12H5M12 19l-7-7 7-7"/>`,
	"landmark":      `<path d="M3 22h18"/><path d="M6 18v-7M10 18v-7M14 18v-7M18 18v-7"/><path d="M12 2 20 7H4z"/>`,
	"lock":          `<rect x="4" y="11" width="16" height="10" rx="2"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/>`,
	"refresh":       `<path d="M21 12a9 9 0 0 1-15.5 6.2L3 16"/><path d="M3 21v-5h5"/><path d="M3 12a9 9 0 0 1 15.5-6.2L21 8"/><path d="M21 3v5h-5"/>`,
	"cloud":         `<path d="M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9z"/>`,
	"send":          `<path d="m22 2-7 20-4-9-9-4z"/><path d="M22 2 11 13"/>`,
	"phone":         `<rect x="6" y="2" width="12" height="20" rx="2.5"/><path d="M11 18h2"/>`,
	"file":          `<path d="M14 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9z"/><path d="M14 3v6h6"/>`,
	"help":          uncategorized.SVG,
	"arrows":        `<path d="M8 3 4 7l4 4"/><path d="M4 7h16"/><path d="m16 21 4-4-4-4"/><path d="M20 17H4"/>`,
	"more":          `<circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/>`,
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

// lookupIcon returns a category icon, falling back to the tag for unknown
// keys (e.g. emoji typed before icons existed) and to "?" for none.
func lookupIcon(key string) catIcon {
	if key == "" {
		return uncategorized
	}
	if ic, ok := categoryIcons[key]; ok {
		return ic
	}
	return categoryIcons["tag"]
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
	ic := lookupIcon(key)
	id := "c-none"
	if key != "" {
		id = "c-tag"
		if _, ok := categoryIcons[key]; ok {
			id = "c-" + key
		}
	}
	cls := "cat-ico"
	if ic.Dark {
		cls += " dark"
	}
	return template.HTML(`<span class="` + cls + `" style="--c:` + ic.Color + `" aria-hidden="true"><svg class="ico"><use href="` +
		spriteURL + `#` + id + `"></use></svg></span>`)
}

// iconAttrs are the data attributes the custom dropdown reads to draw an
// option's icon.
func iconAttrs(key string) template.HTMLAttr {
	ic := lookupIcon(key)
	id := "none"
	if key != "" {
		id = "tag"
		if _, ok := categoryIcons[key]; ok {
			id = key
		}
	}
	dark := ""
	if ic.Dark {
		dark = ` data-dark`
	}
	return template.HTMLAttr(`data-icon="` + id + `" data-color="` + ic.Color + `"` + dark)
}

// categoryColor is the colour charts use for a category.
func categoryColor(key string) string { return lookupIcon(key).Color }
