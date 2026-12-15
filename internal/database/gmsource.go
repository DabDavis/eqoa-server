package database

import (
	"errors"
	"html"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

var escapedByte = regexp.MustCompile(`%[[:xdigit:]]{2}`)

// CheckGMText checks newly authored GM text, never a player's words or
// the history already on a ticket. Don't echo a rejected draft in errors.
func CheckGMText(text string) error {
	// Decode links even when there is a literal percent elsewhere in the line.
	if strings.Contains(text, "%") {
		text = escapedByte.ReplaceAllStringFunc(text, func(s string) string {
			b, _ := url.PathUnescape(s)
			return b
		})
	}
	text = strings.Map(func(r rune) rune {
		if r >= '！' && r <= '～' {
			r -= '！' - '!'
		}
		r = unicode.ToLower(r)
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, html.UnescapeString(text))
	for _, blocked := range []string{"eqoaemu", "sandstorm", "eqoamastersql"} {
		if strings.Contains(text, blocked) {
			return errors.New("blocked source reference, rewrite the message without attribution")
		}
	}
	return nil
}
