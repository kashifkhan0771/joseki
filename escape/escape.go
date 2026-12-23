// Package escape holds auto-escaping modes and the SafeString type.
package escape

import (
	"html"
	"path"
	"strings"
)

// SafeString is text that is already HTML, so it is printed as it is.
// Never make one from text a user typed: that is how scripts get into a page.
type SafeString string

// HTML escapes the characters that mean something in HTML: < > & ' and ".
func HTML(text string) SafeString {
	return SafeString(html.EscapeString(text))
}

// ByExtension says yes for names ending in .html, .htm or .xml.
// It also says yes for an empty name, a template that was not loaded by name.
// We can't tell what such a template is for, and escaping is the safe guess.
func ByExtension(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm", ".xml":
		return true
	}
	return name == ""
}

// Never says no for every name.
func Never(name string) bool { return false }
