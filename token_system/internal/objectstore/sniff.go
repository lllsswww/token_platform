package objectstore

// SniffImage identifies JPEG, PNG, or WebP from the file header.
// The extension is jpg, png, or webp. Content-Type is the matching image type.
func SniffImage(b []byte) (ext, contentType string, ok bool) {
	if len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF {
		return "jpg", "image/jpeg", true
	}
	if len(b) >= 8 && b[0] == 0x89 && b[1] == 'P' && b[2] == 'N' && b[3] == 'G' && b[4] == '\r' && b[5] == '\n' && b[6] == 0x1A && b[7] == '\n' {
		return "png", "image/png", true
	}
	if len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP" {
		return "webp", "image/webp", true
	}
	return "", "", false
}
