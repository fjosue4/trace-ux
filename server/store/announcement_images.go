package store

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"strings"
	"time"
)

// Announcement images are uploaded by an admin and then served to every
// visitor of the customer's site, so they get the same treatment as the
// launcher icon (see widget_icon.go): raster formats only, the format decided
// by decoding the bytes, and bounded size and dimensions. The dashboard
// downscales large pictures before upload, so these limits are a backstop for
// direct API callers rather than something a normal paste runs into.
const (
	MaxAnnouncementImageBytes  = 2 << 20 // 2 MB
	maxAnnouncementImagePixels = 4096
	// AnnouncementImagePath is the public URL prefix.
	AnnouncementImagePath = "/api/announcement-images/"
)

// Display sizes an editor can pick. Markdown has no width syntax and the
// widget shows an image at its natural width (capped at the panel's ~400px of
// text), so a smaller size is a smaller copy of the image, chosen with
// ?size= on its URL. That works with every widget version already deployed.
var announcementImageWidths = map[string]int{
	"small":  160,
	"medium": 260,
}

var announcementImageExt = map[string]string{
	"image/png":  "png",
	"image/jpeg": "jpg",
	"image/gif":  "gif",
}

var errUnsupportedAnnouncementImage = errors.New("image must be a PNG, JPEG or GIF")

type AnnouncementImage struct {
	Key string `json:"key"`
	// URL is the server-relative path; the upload handler makes it absolute.
	URL       string `json:"url"`
	MIME      string `json:"mime"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	CreatedAt int64  `json:"created_at"`
	Bytes     []byte `json:"-"`
}

// DecodeAnnouncementImage validates raw upload bytes and reports the real format.
func DecodeAnnouncementImage(raw []byte) (mime string, width, height int, err error) {
	if len(raw) == 0 {
		return "", 0, 0, errors.New("image is empty")
	}
	if len(raw) > MaxAnnouncementImageBytes {
		return "", 0, 0, fmt.Errorf("image must be at most %d MB", MaxAnnouncementImageBytes>>20)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return "", 0, 0, errUnsupportedAnnouncementImage
	}
	mime, ok := rasterImageMIME[format]
	if !ok {
		return "", 0, 0, errUnsupportedAnnouncementImage
	}
	if cfg.Width < 1 || cfg.Height < 1 {
		return "", 0, 0, errUnsupportedAnnouncementImage
	}
	if cfg.Width > maxAnnouncementImagePixels || cfg.Height > maxAnnouncementImagePixels {
		return "", 0, 0, fmt.Errorf("image must be at most %dx%d pixels", maxAnnouncementImagePixels, maxAnnouncementImagePixels)
	}
	return mime, cfg.Width, cfg.Height, nil
}

// announcementImageURL is the public path, with an extension so a visitor who
// saves the picture gets a usable file name. The extension is not part of the key.
func announcementImageURL(key, mime string) string {
	return AnnouncementImagePath + key + "." + announcementImageExt[mime]
}

// SplitAnnouncementImageFile turns the last URL segment ("<key>.png") into the key.
func SplitAnnouncementImageFile(file string) string {
	key, _, _ := strings.Cut(file, ".")
	return key
}

// SaveAnnouncementImage stores an image for siteID, with its smaller copies,
// and returns it with its public URL. sql.ErrNoRows means the site does not
// exist; any other error is a rejected image whose message is written for the
// person who chose it.
func (s *Store) SaveAnnouncementImage(siteID int64, raw []byte) (AnnouncementImage, error) {
	mime, width, height, err := DecodeAnnouncementImage(raw)
	if err != nil {
		return AnnouncementImage{}, err
	}
	var exists int
	if err := s.DB.QueryRow(`SELECT 1 FROM sites WHERE id = ?`, siteID).Scan(&exists); err != nil {
		return AnnouncementImage{}, err
	}
	small, medium, err := announcementImageCopies(raw, mime, width)
	if err != nil {
		return AnnouncementImage{}, errUnsupportedAnnouncementImage
	}
	var key [16]byte
	if _, err := rand.Read(key[:]); err != nil {
		return AnnouncementImage{}, err
	}
	img := AnnouncementImage{
		Key:       hex.EncodeToString(key[:]),
		MIME:      mime,
		Width:     width,
		Height:    height,
		CreatedAt: time.Now().Unix(),
		Bytes:     raw,
	}
	img.URL = announcementImageURL(img.Key, img.MIME)
	_, err = s.DB.Exec(`INSERT INTO announcement_images (key, site_id, mime, bytes, small, medium, width, height, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		img.Key, siteID, img.MIME, img.Bytes, small, medium, img.Width, img.Height, img.CreatedAt)
	if err != nil {
		return AnnouncementImage{}, fmt.Errorf("save announcement image: %w", err)
	}
	return img, nil
}

// GetAnnouncementImage returns the image in the requested size ("small",
// "medium", anything else for the original), or nil when the key is unknown.
// A size with no stored copy falls back to the original.
func (s *Store) GetAnnouncementImage(key, size string) (*AnnouncementImage, error) {
	column := "bytes"
	if _, ok := announcementImageWidths[size]; ok {
		column = "COALESCE(" + size + ", bytes)"
	}
	var img AnnouncementImage
	err := s.DB.QueryRow(`SELECT key, mime, width, height, created_at, `+column+` FROM announcement_images WHERE key = ?`, key).
		Scan(&img.Key, &img.MIME, &img.Width, &img.Height, &img.CreatedAt, &img.Bytes)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	img.URL = announcementImageURL(img.Key, img.MIME)
	return &img, nil
}

// DeleteOrphanAnnouncementImages removes images created before olderThan that
// no announcement body of the same site mentions. The grace period covers an
// upload whose draft has not been saved yet, and deleting an announcement
// simply leaves its images to this sweep, which keeps a picture pasted into a
// second post alive.
func (s *Store) DeleteOrphanAnnouncementImages(olderThan int64) (int64, error) {
	res, err := s.DB.Exec(`DELETE FROM announcement_images
		WHERE created_at < ?
		AND NOT EXISTS (
			SELECT 1 FROM announcements a
			WHERE a.site_id = announcement_images.site_id
			AND instr(a.body, announcement_images.key) > 0
		)`, olderThan)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// announcementImageCopies makes the small and medium copies of an image. A
// copy is nil when the original is already no wider than it, and for GIFs,
// whose animation a single redrawn frame would lose.
func announcementImageCopies(raw []byte, mime string, width int) (small, medium []byte, err error) {
	if mime == "image/gif" || width <= announcementImageWidths["small"] {
		return nil, nil, nil
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	rgba := image.NewRGBA(src.Bounds())
	draw.Draw(rgba, rgba.Bounds(), src, src.Bounds().Min, draw.Src)
	out := map[string][]byte{}
	for size, target := range announcementImageWidths {
		if width <= target {
			continue
		}
		encoded, err := encodeAnnouncementImage(downscale(rgba, target), mime)
		if err != nil {
			return nil, nil, err
		}
		out[size] = encoded
	}
	return out["small"], out["medium"], nil
}

func encodeAnnouncementImage(img image.Image, mime string) ([]byte, error) {
	var buf bytes.Buffer
	var err error
	if mime == "image/jpeg" {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85})
	} else {
		err = (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&buf, img)
	}
	return buf.Bytes(), err
}

// downscale shrinks src to width w by averaging the source pixels each output
// pixel covers (a box filter). Screenshots shrink by large factors here, and
// averaging keeps text legible where sampling single pixels would alias. The
// standard library has no resampler, and this avoids a dependency for it.
func downscale(src *image.RGBA, w int) *image.RGBA {
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	h := max(1, (sh*w+sw/2)/sw)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0, y1 := y*sh/h, max((y+1)*sh/h, y*sh/h+1)
		for x := 0; x < w; x++ {
			x0, x1 := x*sw/w, max((x+1)*sw/w, x*sw/w+1)
			var r, g, b, a, n uint64
			for sy := y0; sy < y1; sy++ {
				row := src.Pix[sy*src.Stride:]
				for sx := x0; sx < x1; sx++ {
					p := row[sx*4 : sx*4+4]
					r += uint64(p[0])
					g += uint64(p[1])
					b += uint64(p[2])
					a += uint64(p[3])
					n++
				}
			}
			d := dst.Pix[y*dst.Stride+x*4:]
			d[0], d[1], d[2], d[3] = uint8(r/n), uint8(g/n), uint8(b/n), uint8(a/n)
		}
	}
	return dst
}
