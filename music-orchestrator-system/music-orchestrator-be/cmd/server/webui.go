package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
)

// appJSTag is how index.html loads the dashboard script. loadAdminUI rewrites
// it to carry the script's content hash.
const appJSTag = `<script src="/admin/app.js"></script>`

type adminUI struct {
	login []byte
	index []byte
	appJS []byte
}

// loadAdminUI reads the embedded admin pages once and points index.html at
// /admin/app.js?v=<hash of app.js>. Each build that changes app.js gets a URL
// no browser or proxy has cached, so a new page never runs an old script that
// still looks for inputs the page no longer has.
func loadAdminUI(web fs.FS) (adminUI, error) {
	var ui adminUI
	var err error
	if ui.login, err = fs.ReadFile(web, "login.html"); err != nil {
		return ui, err
	}
	if ui.appJS, err = fs.ReadFile(web, "app.js"); err != nil {
		return ui, err
	}
	index, err := fs.ReadFile(web, "index.html")
	if err != nil {
		return ui, err
	}
	if bytes.Count(index, []byte(appJSTag)) != 1 {
		return ui, fmt.Errorf("index.html must load the dashboard script exactly once as %s", appJSTag)
	}
	sum := sha256.Sum256(ui.appJS)
	versioned := fmt.Sprintf(`<script src="/admin/app.js?v=%s"></script>`, hex.EncodeToString(sum[:])[:12])
	ui.index = bytes.Replace(index, []byte(appJSTag), []byte(versioned), 1)
	return ui, nil
}

// writeUIFile sends an admin page or script and makes the browser check back
// with the server before reusing it, so a redeploy shows up on the next load.
func writeUIFile(w http.ResponseWriter, contentType string, data []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}
