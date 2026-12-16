// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"fmt"
	"html"
	"strings"
)

// textWidth approximates the rendered width of s in 11px Verdana, the font
// of flat badges, close enough to size the two halves.
func textWidth(s string) float64 {
	w := 0.0
	for _, r := range s {
		switch {
		case strings.ContainsRune("iljI.,:;'|!", r):
			w += 3.4
		case strings.ContainsRune("ftr ()[]", r):
			w += 4.6
		case strings.ContainsRune("mwMW", r):
			w += 10.5
		case r >= 'A' && r <= 'Z':
			w += 7.6
		case r >= '0' && r <= '9':
			w += 7
		case r == '·':
			w += 4.3
		default:
			w += 6.6
		}
	}
	return w
}

// renderBadge draws a flat badge. Label and message are escaped; colors
// come from a fixed set, never from the request.
func renderBadge(label, message, color string) []byte {
	lw := int(textWidth(label)) + 12
	mw := int(textWidth(message)) + 12
	total := lw + mw
	l, m := html.EscapeString(label), html.EscapeString(message)
	return []byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="20" role="img" aria-label="%s: %s">`+
		`<title>%s: %s</title>`+
		`<linearGradient id="s" x2="0" y2="100%%"><stop offset="0" stop-color="#bbb" stop-opacity=".1"/><stop offset="1" stop-opacity=".1"/></linearGradient>`+
		`<clipPath id="r"><rect width="%d" height="20" rx="3" fill="#fff"/></clipPath>`+
		`<g clip-path="url(#r)"><rect width="%d" height="20" fill="#555"/><rect x="%d" width="%d" height="20" fill="%s"/><rect width="%d" height="20" fill="url(#s)"/></g>`+
		`<g fill="#fff" text-anchor="middle" font-family="Verdana,Geneva,DejaVu Sans,sans-serif" font-size="11">`+
		`<text x="%d" y="15" fill="#010101" fill-opacity=".3">%s</text><text x="%d" y="14">%s</text>`+
		`<text x="%d" y="15" fill="#010101" fill-opacity=".3">%s</text><text x="%d" y="14">%s</text></g></svg>`,
		total, l, m, l, m, total, lw, lw, mw, color, total,
		lw/2, l, lw/2, l, lw+mw/2, m, lw+mw/2, m))
}
