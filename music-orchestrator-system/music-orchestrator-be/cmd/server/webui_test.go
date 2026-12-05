package main

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

func TestLoadAdminUIVersionsScript(t *testing.T) {
	web := fstest.MapFS{
		"login.html": {Data: []byte("login")},
		"index.html": {Data: []byte("<body>" + appJSTag + "</body>")},
		"app.js":     {Data: []byte("console.log(1)")},
	}
	ui, err := loadAdminUI(web)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(ui.index), appJSTag) || !strings.Contains(string(ui.index), `/admin/app.js?v=`) {
		t.Fatalf("script tag not versioned: %s", ui.index)
	}

	// A different app.js must produce a different script URL.
	web["app.js"] = &fstest.MapFile{Data: []byte("console.log(2)")}
	ui2, err := loadAdminUI(web)
	if err != nil {
		t.Fatal(err)
	}
	if string(ui.index) == string(ui2.index) {
		t.Fatal("changing app.js did not change the script URL")
	}
}

func TestEmbeddedAdminUILoads(t *testing.T) {
	web, err := fs.Sub(webAssets, "web")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := loadAdminUI(web); err != nil {
		t.Fatal(err)
	}
}
