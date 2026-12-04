package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"trace-ux/server/store"
)

// Announcement images reach every visitor of the customer's site, so like the
// launcher icon they must be raster images whose type comes from the bytes.
func TestAnnouncementImageRejectsNonRasterUploads(t *testing.T) {
	rejects := map[string][]byte{
		"svg with script": []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64"><script>alert(1)</script></svg>`),
		"html":            []byte(`<html><script>alert(1)</script></html>`),
		"empty":           {},
		"png magic only":  []byte("\x89PNG\r\n\x1a\n"),
	}
	for name, raw := range rejects {
		if _, _, _, err := store.DecodeAnnouncementImage(raw); err == nil {
			t.Errorf("DecodeAnnouncementImage accepted %s", name)
		}
	}

	if mime, w, h, err := store.DecodeAnnouncementImage(testPNG(t, 1200, 630)); err != nil || mime != "image/png" || w != 1200 || h != 630 {
		t.Fatalf("png: mime=%q %dx%d err=%v", mime, w, h, err)
	}
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 40, 20)), nil); err != nil {
		t.Fatal(err)
	}
	if mime, _, _, err := store.DecodeAnnouncementImage(jpg.Bytes()); err != nil || mime != "image/jpeg" {
		t.Fatalf("jpeg: mime=%q err=%v", mime, err)
	}
	var g bytes.Buffer
	if err := gif.Encode(&g, image.NewPaletted(image.Rect(0, 0, 4, 4), color.Palette{color.Black, color.White}), nil); err != nil {
		t.Fatal(err)
	}
	if mime, _, _, err := store.DecodeAnnouncementImage(g.Bytes()); err != nil || mime != "image/gif" {
		t.Fatalf("gif: mime=%q err=%v", mime, err)
	}
}

func TestAnnouncementImageBoundsSize(t *testing.T) {
	if _, _, _, err := store.DecodeAnnouncementImage(testPNG(t, 4097, 10)); err == nil {
		t.Error("accepted a 4097px wide image, want a dimension rejection")
	}
	tooBig := append(testPNG(t, 10, 10), make([]byte, store.MaxAnnouncementImageBytes)...)
	if _, _, _, err := store.DecodeAnnouncementImage(tooBig); err == nil {
		t.Error("accepted an image over the byte limit")
	}
}

func uploadAnnouncementImage(t *testing.T, baseURL string, cookie *http.Cookie, siteID int64, raw []byte) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/sites/%d/announcement-images", baseURL, siteID), bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/octet-stream")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestAnnouncementImageUploadAndServe(t *testing.T) {
	srv, ts := newTestServer(t)
	site, err := srv.store.CreateSite("Site", "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	admin := login(t, ts.URL, "admin", "pw")

	var img store.AnnouncementImage
	decodeBody(t, uploadAnnouncementImage(t, ts.URL, admin, site.ID, testPNG(t, 320, 180)), http.StatusCreated, &img)
	// Absolute: the widget renders the body on the customer's own domain.
	if img.URL != ts.URL+store.AnnouncementImagePath+img.Key+".png" || len(img.Key) != 32 || img.Width != 320 || img.Height != 180 {
		t.Fatalf("unexpected upload response: %+v", img)
	}

	// Served without a session: visitors on the customer's site load it.
	resp, err := http.Get(img.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Content-Type"); got != "image/png" {
		t.Errorf("Content-Type = %q, want image/png", got)
	}
	if got := resp.Header.Get("Content-Security-Policy"); !strings.Contains(got, "sandbox") {
		t.Errorf("Content-Security-Policy = %q, want a sandbox", got)
	}
	if got := resp.Header.Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Errorf("Cache-Control = %q, want an immutable response", got)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}

	for _, path := range []string{store.AnnouncementImagePath + strings.Repeat("0", 32) + ".png", store.AnnouncementImagePath + "short.png"} {
		missing, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		missing.Body.Close()
		if missing.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, missing.StatusCode)
		}
	}
}

func TestAnnouncementImageUploadRejections(t *testing.T) {
	env := newAnalyzeTestEnv(t)
	viewer, _ := env.addUser(t, "viewer1", "viewer")
	png := testPNG(t, 32, 32)

	cases := []struct {
		name   string
		cookie *http.Cookie
		site   int64
		raw    []byte
		want   int
	}{
		{"no session", nil, env.site1, png, http.StatusUnauthorized},
		{"viewer", viewer, env.site1, png, http.StatusForbidden},
		{"svg", env.admin, env.site1, []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), http.StatusBadRequest},
		{"unknown site", env.admin, 999999, png, http.StatusNotFound},
		{"too large", env.admin, env.site1, append(png, make([]byte, store.MaxAnnouncementImageBytes)...), http.StatusRequestEntityTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expectStatus(t, uploadAnnouncementImage(t, env.url, tc.cookie, tc.site, tc.raw), tc.want)
		})
	}
}

// An image survives while an announcement of its own site mentions it, and an
// unsaved upload gets a grace period before it counts as unused.
func TestDeleteOrphanAnnouncementImages(t *testing.T) {
	srv, _ := newTestServer(t)
	siteA, err := srv.store.CreateSite("A", "https://a.example.com")
	if err != nil {
		t.Fatal(err)
	}
	siteB, err := srv.store.CreateSite("B", "https://b.example.com")
	if err != nil {
		t.Fatal(err)
	}
	save := func(siteID int64) store.AnnouncementImage {
		img, err := srv.store.SaveAnnouncementImage(siteID, testPNG(t, 16, 16))
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	used, unused, otherSite := save(siteA.ID), save(siteA.ID), save(siteA.ID)
	now := time.Now().Unix()
	for _, a := range []struct {
		site int64
		body string
	}{
		{siteA.ID, fmt.Sprintf("Look:\n\n![shot](https://traceux.example.com%s?size=medium)", used.URL)},
		// Mentioned only by another site's post, which cannot keep it alive.
		{siteB.ID, fmt.Sprintf("![x](%s)", otherSite.URL)},
	} {
		if _, err := srv.store.DB.Exec(`INSERT INTO announcements(site_id,title,body,created_at,updated_at) VALUES(?,?,?,?,?)`, a.site, "t", a.body, now, now); err != nil {
			t.Fatal(err)
		}
	}

	// Inside the grace period nothing goes.
	if n, err := srv.store.DeleteOrphanAnnouncementImages(now - 3600); err != nil || n != 0 {
		t.Fatalf("within grace: removed %d, err %v; want 0", n, err)
	}
	n, err := srv.store.DeleteOrphanAnnouncementImages(now + 1)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("removed %d images, want 2", n)
	}
	for _, tc := range []struct {
		img  store.AnnouncementImage
		kept bool
	}{{used, true}, {unused, false}, {otherSite, false}} {
		got, err := srv.store.GetAnnouncementImage(tc.img.Key, "")
		if err != nil {
			t.Fatal(err)
		}
		if (got != nil) != tc.kept {
			t.Errorf("image %s kept = %v, want %v", tc.img.Key, got != nil, tc.kept)
		}
	}
}

// Small and Medium are smaller copies served from the same URL with ?size=,
// because the deployed widget shows an image at its natural width and cannot
// be told to shrink it.
func TestAnnouncementImageSizes(t *testing.T) {
	srv, ts := newTestServer(t)
	site, err := srv.store.CreateSite("Site", "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	served := func(url string) (string, image.Config) {
		t.Helper()
		resp, err := http.Get(ts.URL + url)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d", url, resp.StatusCode)
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("GET %s: %v", url, err)
		}
		return format, cfg
	}
	save := func(raw []byte) store.AnnouncementImage {
		img, err := srv.store.SaveAnnouncementImage(site.ID, raw)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}

	png := save(testPNG(t, 1200, 600))
	for size, want := range map[string][2]int{"": {1200, 600}, "medium": {260, 130}, "small": {160, 80}, "huge": {1200, 600}} {
		format, cfg := served(png.URL + "?size=" + size)
		if format != "png" || cfg.Width != want[0] || cfg.Height != want[1] {
			t.Errorf("png size %q: %s %dx%d, want png %dx%d", size, format, cfg.Width, cfg.Height, want[0], want[1])
		}
	}

	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 800, 400)), nil); err != nil {
		t.Fatal(err)
	}
	if format, cfg := served(save(jpg.Bytes()).URL + "?size=small"); format != "jpeg" || cfg.Width != 160 {
		t.Errorf("jpeg small: %s %d wide, want jpeg 160", format, cfg.Width)
	}

	// Never enlarged: an image narrower than a size is served as uploaded.
	if _, cfg := served(save(testPNG(t, 200, 100)).URL + "?size=medium"); cfg.Width != 200 {
		t.Errorf("narrow medium: %d wide, want the original 200", cfg.Width)
	}

	// GIFs keep their animation, so they have no smaller copies.
	var g bytes.Buffer
	if err := gif.Encode(&g, image.NewPaletted(image.Rect(0, 0, 600, 300), color.Palette{color.Black, color.White}), nil); err != nil {
		t.Fatal(err)
	}
	gifImg := save(g.Bytes())
	if !strings.HasSuffix(gifImg.URL, ".gif") {
		t.Errorf("gif URL %q, want a .gif extension", gifImg.URL)
	}
	if format, cfg := served(gifImg.URL + "?size=small"); format != "gif" || cfg.Width != 600 {
		t.Errorf("gif small: %s %d wide, want the original gif", format, cfg.Width)
	}
}
