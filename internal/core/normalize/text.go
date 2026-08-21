package normalize

import (
	"strings"
	"unicode/utf8"
)

func CatalogKey(value string) string {
	return strings.Trim(strings.ToLower(strings.TrimSpace(value)), "/")
}

func Dimension(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func Text(value string) string {
	value = strings.TrimSpace(value)
	if !utf8.ValidString(value) {
		value = strings.ToValidUTF8(value, "�")
	}
	const maxRunes = 512
	if utf8.RuneCountInString(value) <= maxRunes {
		return value
	}
	return string([]rune(value)[:maxRunes])
}
