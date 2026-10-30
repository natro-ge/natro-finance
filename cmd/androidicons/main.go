// Command androidicons writes the dashboard's icons into the phone app: one
// vector drawable per glyph and Glyphs.kt, which maps the API's icon keys to
// them (PLAN.md section 10.2). Run it after changing internal/web/icons.go:
//
//	go generate ./internal/web
package main

import (
	"flag"
	"log"
	"os"
	"path/filepath"
	"strings"

	"tuxa.ge/finance/internal/web"
)

func main() {
	root := flag.String("root", ".", "the repository's root")
	flag.Parse()
	files, kotlin, err := web.AndroidIcons()
	if err != nil {
		log.Fatal(err)
	}
	res := filepath.Join(*root, web.AndroidDrawableDir)
	// Icons removed from icons.go go from the app too.
	old, _ := filepath.Glob(filepath.Join(res, "*.xml"))
	for _, f := range old {
		name := filepath.Base(f)
		if _, ok := files[name]; !ok && (strings.HasPrefix(name, "cat_") || strings.HasPrefix(name, "ui_")) {
			if err := os.Remove(f); err != nil {
				log.Fatal(err)
			}
		}
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(res, name), body, 0o644); err != nil {
			log.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(*root, web.AndroidGlyphsFile), kotlin, 0o644); err != nil {
		log.Fatal(err)
	}
	log.Printf("wrote %d drawables and Glyphs.kt", len(files))
}
