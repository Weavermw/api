// Package brand embeds the Weaver360 product logo so generated PDFs and
// emails can brand themselves without external assets.
package brand

import _ "embed"

// LogoPNG is the Weaver360 logo (PNG, 889x281) used on invoices and emails.
//
//go:embed logo.png
var LogoPNG []byte
