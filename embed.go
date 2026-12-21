package cardmasterlocal

import (
	"embed"
	"io/fs"
)

//go:embed client locales
var Files embed.FS

var WebFS, _ = fs.Sub(Files, "client")
var LocalesFS, _ = fs.Sub(Files, "locales")
