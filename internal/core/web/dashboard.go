package web

import _ "embed"

//go:embed dashboard.html
var dashboardHTML []byte

// Dashboard returns an isolated copy of the embedded management dashboard.
func Dashboard() []byte {
	return append([]byte(nil), dashboardHTML...)
}
