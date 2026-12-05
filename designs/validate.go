package designs

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // registers JPEG with image.DecodeConfig
	_ "image/png"  // registers PNG with image.DecodeConfig
	"strings"
	"unicode/utf8"
)

// Upload limits.
const (
	MaxRasterBytes = 20 << 20 // PNG, JPEG and HEIC
	MaxSVGBytes    = 5 << 20
	MaxUploadSize  = MaxRasterBytes
	MaxDimension   = 8000 // pixels per side for PNG, JPEG and HEIC uploads
	MaxTitleLen    = 80
	MaxDescLen     = 2000
	MaxCategories  = 3
	MaxTags        = 10
	MaxTagLen      = 30
)

// Problems users can fix. The messages are shown on the upload form.
var (
	ErrUnsupportedType = errors.New("upload a PNG, JPEG, HEIC or SVG file")
	ErrTooLarge        = fmt.Errorf("PNG, JPEG and HEIC files can be up to %d MB and SVG files up to %d MB", MaxRasterBytes>>20, MaxSVGBytes>>20)
	ErrTooManyPixels   = fmt.Errorf("images can be up to %d pixels on each side", MaxDimension)
	ErrBadImage        = errors.New("this image file is damaged or incomplete")
	ErrNoSubject       = errors.New("we couldn't find a clear subject to cut out of this picture. Try another one, or upload it without removing the background")
	ErrBackgroundSVG   = errors.New("background removal works on PNG, JPEG and HEIC pictures, not SVG files")
	ErrPreviewSVG      = errors.New("SVG files don't need a preview from the server")
	ErrNoRemover       = errors.New("background removal isn't available on this server")
	ErrBadMask         = errors.New("the edited cut-out doesn't match this picture. Remove the background again and redo the edits")
	ErrMaskErased      = errors.New("the edited cut-out keeps almost nothing of the picture. Bring back more of it with the brush")
)

var (
	pngSignature  = []byte("\x89PNG\r\n\x1a\n")
	jpegSignature = []byte("\xff\xd8\xff")
)

// heicBrands are the file-type brands of HEIC and HEIF pictures: the first
// four are HEVC stills (what iPhones save), the last two the generic HEIF
// brands some other cameras use.
var heicBrands = []string{"heic", "heix", "heim", "heis", "mif1", "msf1"}

// IsHEIC reports whether the bytes are a HEIC or HEIF picture, from the
// "ftyp" box at the start of the file.
func IsHEIC(data []byte) bool {
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return false
	}
	for _, b := range heicBrands {
		if string(data[8:12]) == b {
			return true
		}
	}
	return false
}

// DetectFormat decides the file type from its content, never its name.
func DetectFormat(data []byte) (string, error) {
	switch {
	case bytes.HasPrefix(data, pngSignature):
		return FormatPNG, nil
	case bytes.HasPrefix(data, jpegSignature):
		return FormatJPEG, nil
	}
	// SVG is XML, so it starts with "<" after an optional BOM and
	// whitespace. SanitizeSVG checks the rest.
	trimmed := bytes.TrimLeft(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), " \t\r\n")
	if bytes.HasPrefix(trimmed, []byte("<")) {
		return FormatSVG, nil
	}
	return "", ErrUnsupportedType
}

// CheckFile validates an upload's bytes and returns its format and, for
// SVG, the sanitized file to store instead of the original. Transparency is
// not required: the processing job decides the cut shape.
func CheckFile(data []byte) (format string, stored []byte, err error) {
	format, err = DetectFormat(data)
	if err != nil {
		return "", nil, err
	}
	if format == FormatSVG {
		if len(data) > MaxSVGBytes {
			return "", nil, ErrTooLarge
		}
		clean, err := SanitizeSVG(data)
		if err != nil {
			return "", nil, err
		}
		return FormatSVG, clean, nil
	}
	if len(data) > MaxRasterBytes {
		return "", nil, ErrTooLarge
	}
	// DecodeConfig reads only the header, so huge images are refused
	// before anything decodes their pixels.
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", nil, ErrBadImage
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxDimension || cfg.Height > MaxDimension {
		return "", nil, ErrTooManyPixels
	}
	return format, data, nil
}

// Details are the editable fields of a design.
type Details struct {
	Title       string
	Description string
	Visibility  string
	Categories  []string // slugs
	Tags        []string // normalized
	// RemoveBackground is an upload option, not a stored field: cut the
	// subject out of a PNG or JPEG before storing it. SVGs ignore it.
	RemoveBackground bool
	// Crop is an upload option too: trim the empty canvas around the
	// artwork (transparent margins, or what background removal cleared).
	Crop bool
	// Mask is the upload form's edited background-removal mask (see
	// processing.RemoveBackground), or nil to let the model find the
	// subject. It only counts with RemoveBackground.
	Mask []byte
}

// FieldErrors maps form field names to messages.
type FieldErrors map[string]string

func (f FieldErrors) Error() string { return "invalid design details" }

// ParseDetails cleans and checks form input. validCategory reports whether
// a category slug exists.
func ParseDetails(title, description, visibility string, categories []string, tags string, validCategory func(string) bool) (Details, FieldErrors) {
	errs := FieldErrors{}
	d := Details{
		Title:       strings.Join(strings.Fields(title), " "),
		Description: strings.TrimSpace(strings.ReplaceAll(description, "\r\n", "\n")),
		Visibility:  visibility,
	}
	switch n := utf8.RuneCountInString(d.Title); {
	case n == 0:
		errs["title"] = "Add a title."
	case n > MaxTitleLen:
		errs["title"] = fmt.Sprintf("Titles can be up to %d characters.", MaxTitleLen)
	}
	if utf8.RuneCountInString(d.Description) > MaxDescLen {
		errs["description"] = fmt.Sprintf("Descriptions can be up to %d characters.", MaxDescLen)
	}
	if d.Visibility != VisibilityPublic && d.Visibility != VisibilityPrivate {
		errs["visibility"] = "Choose public or private."
	}
	seen := map[string]bool{}
	for _, c := range categories {
		if c == "" || seen[c] {
			continue
		}
		if !validCategory(c) {
			errs["categories"] = "Choose categories from the list."
			continue
		}
		seen[c] = true
		d.Categories = append(d.Categories, c)
	}
	if len(d.Categories) > MaxCategories {
		errs["categories"] = fmt.Sprintf("Choose up to %d categories.", MaxCategories)
	}
	d.Tags = ParseTags(tags)
	if len(d.Tags) > MaxTags {
		errs["tags"] = fmt.Sprintf("Use up to %d tags.", MaxTags)
	}
	if len(errs) == 0 {
		return d, nil
	}
	return d, errs
}

// ParseTags splits comma-separated input into normalized, unique tags.
func ParseTags(input string) []string {
	var tags []string
	seen := map[string]bool{}
	for _, part := range strings.FieldsFunc(input, func(r rune) bool { return r == ',' || r == '\n' || r == '#' }) {
		t := NormalizeTag(part)
		if t != "" && !seen[t] {
			seen[t] = true
			tags = append(tags, t)
		}
	}
	return tags
}

// NormalizeTag lowercases a tag and keeps only ASCII letters and digits,
// joining words with single hyphens: " Space  Cat! " becomes "space-cat".
func NormalizeTag(s string) string {
	var b strings.Builder
	pendingHyphen := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			if pendingHyphen && b.Len() > 0 {
				b.WriteByte('-')
			}
			pendingHyphen = false
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '_' || r == '\t':
			pendingHyphen = true
		}
	}
	t := b.String()
	if len(t) > MaxTagLen {
		t = strings.TrimRight(t[:MaxTagLen], "-")
	}
	return t
}
