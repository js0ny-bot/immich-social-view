// Command fake-immich runs the in-memory fake Immich server with seed data,
// for developing the UI without a real Immich deployment. Every request
// and JSON response is checked against the embedded Immich OpenAPI spec;
// mismatches are logged.
package main

import (
	"flag"
	"fmt"
	"image/color"
	"log/slog"
	"net/http"
	"os"
	"time"

	"immich-social-view/internal/fakeimmich"
	"immich-social-view/internal/logx"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:2283", "listen address")
	key := flag.String("api-key", "fake-api-key", "API key clients must send")
	n := flag.Int("images", 24, "number of tagged images to seed")
	flag.Parse()
	log := logx.Module(logx.New(os.Stderr, slog.LevelInfo), "fake-immich")

	f := fakeimmich.New(*key)
	tag := f.AddTag("social")
	sub := f.AddTag("social/travel")
	other := f.AddTag("private")
	now := time.Now()
	palette := []color.RGBA{{180, 60, 60, 255}, {60, 140, 80, 255}, {60, 90, 170, 255}, {170, 140, 40, 255}, {120, 60, 150, 255}}
	for i := 0; i < *n; i++ {
		t := tag.ID
		if i%5 == 4 {
			t = sub.ID // descendant tags are in scope too
		}
		f.AddImage(fmt.Sprintf("IMG_%04d.jpg", i), now.Add(-time.Duration(i)*6*time.Hour), palette[i%len(palette)], t)
	}
	f.AddVideo("VID_0001.mp4", now.Add(-90*time.Minute), tag.ID)
	priv := f.AddImage("secret.jpg", now, color.RGBA{0, 0, 0, 255}, other.ID)

	c, err := fakeimmich.NewConformance(f)
	if err != nil {
		log.Error(err.Error())
		os.Exit(1)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		before := len(c.Violations())
		c.ServeHTTP(w, r)
		for _, v := range c.Violations()[before:] {
			log.Warn("spec violation", "detail", v)
		}
	})
	log.Info("serving", "spec", fakeimmich.SpecVersion, "url", "http://"+*addr, "api_key", *key,
		"tag", tag.Value, "tag_id", tag.ID, "out_of_scope_asset", priv.ID)
	err = http.ListenAndServe(*addr, h)
	log.Error(err.Error())
	os.Exit(1)
}
