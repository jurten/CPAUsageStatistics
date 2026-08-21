package runtime

import "github.com/onevent/cpa-usage-statistics/internal/core/normalize"

func normalizeCatalogKey(value string) string { return normalize.CatalogKey(value) }
func normalizeDimension(value string) string  { return normalize.Dimension(value) }
func cleanDimension(value string) string      { return normalize.Text(value) }
