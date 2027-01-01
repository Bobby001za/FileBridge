// Package ui embeds the interface shared by the Windows and Android apps.
package ui

import "embed"

//go:embed *.html *.css *.js *.svg
var Files embed.FS
