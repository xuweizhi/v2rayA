package service

import (
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/v2rayA/v2rayA/common"
)

// An empty header explicitly retracts an announcement, even if the body still
// has one. An encoding error only invalidates this piece of provider metadata.
func subscriptionAnnouncement(header http.Header, body *string, previous string) string {
	var value string
	if values := header.Values("Announce"); len(values) > 0 {
		value = values[0]
	} else if body != nil {
		value = *body
	}
	value = strings.TrimSpace(value)
	if encoded, ok := strings.CutPrefix(value, "base64:"); ok {
		decoded, err := common.Base64StdDecode(encoded)
		if err != nil {
			return previous
		}
		value = decoded
	}
	if !utf8.ValidString(value) {
		return previous
	}
	value = strings.TrimSpace(strings.ReplaceAll(value, "\r\n", "\n"))
	const maxAnnouncementRunes = 200
	runes := make([]rune, 0, maxAnnouncementRunes)
	for _, r := range value {
		switch r {
		case '\r':
			r = '\n'
		case '\t':
			r = ' '
		default:
			if r != '\n' && unicode.IsControl(r) {
				continue
			}
		}
		runes = append(runes, r)
		if len(runes) == maxAnnouncementRunes {
			break
		}
	}
	return strings.TrimSpace(string(runes))
}
