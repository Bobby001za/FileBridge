// Package ui embeds the interface shared by the Windows and Android apps.
package ui

import "embed"

//go:embed *.html *.css *.js *.svg *.woff2 *.txt
var Files embed.FS
