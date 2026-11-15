package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kdudkov/tileproxy/pkg/model"
)

func TestHTTPRoutes(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/2/1/3" {
			t.Errorf("unexpected tile coordinates: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte("tile data"))
	}))
	defer upstream.Close()

	app := NewApp("")
	defer app.close()
	app.layers.Add(model.NewProxy(&model.LayerDescription{
		Key: "test layer", Name: "Test layer", MaxZoom: 10,
		Url: upstream.URL + "/{z}/{x}/{y}", TileType: "png",
	}, app.logger, t.TempDir()))
	server := NewHttp(app)

	for _, tc := range []struct {
		method, path, body, contentType, location string
		status                                    int
	}{
		{"GET", "/", "Test layer", "text/html", "", 200},
		{"GET", "/layers", `"url":"http://example.com/tiles/test+layer/{z}/{x}/{y}"`, "application/json", "", 200},
		{"GET", "/tilejson", `"tilejson":"3.0.0"`, "application/json", "", 200},
		{"GET", "/map", "", "", "/static/map.html", 302},
		{"GET", "/static/map.html", "<html", "text/html", "", 200},
		{"GET", "/static/js/main.js", "const", "javascript", "", 200},
		{"HEAD", "/static/map.html", "", "text/html", "", 200},
		{"GET", "/static/missing", "", "", "", 404},
		{"GET", "/tiles/test+layer/2/1/3", "tile data", "image/png", "", 200},
		{"GET", "/tiles/missing/2/1/3", "layer missing is not found", "", "", 404},
		{"GET", "/tiles/test+layer/no/1/3", "error: invalid zoom value", "", "", 400},
		{"GET", "/tiles/test+layer/2/no/3", "error: invalid x value", "", "", 400},
		{"GET", "/tiles/test+layer/2/1/no", "error: invalid y value", "", "", 400},
		{"GET", "/tiles/test+layer/999999999999999999999/1/3", "error: invalid zoom value", "", "", 400},
		{"OPTIONS", "/tiles/test+layer/2/1/3", "", "", "", 204},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req, err := http.NewRequest(tc.method, "http://example.com"+tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Origin", "https://example.org")
			if tc.method == http.MethodOptions {
				req.Header.Set("Access-Control-Request-Method", "GET")
			}
			resp, err := server.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != tc.status {
				t.Fatalf("status = %d, want %d; body: %s", resp.StatusCode, tc.status, body)
			}
			if !strings.Contains(string(body), tc.body) {
				t.Errorf("body %q does not contain %q", body, tc.body)
			}
			if !strings.Contains(resp.Header.Get("Content-Type"), tc.contentType) {
				t.Errorf("Content-Type = %q, want %q", resp.Header.Get("Content-Type"), tc.contentType)
			}
			if resp.Header.Get("Location") != tc.location {
				t.Errorf("Location = %q, want %q", resp.Header.Get("Location"), tc.location)
			}
			if resp.Header.Get("Access-Control-Allow-Origin") != "*" {
				t.Errorf("Access-Control-Allow-Origin = %q", resp.Header.Get("Access-Control-Allow-Origin"))
			}
			if tc.method == http.MethodHead && len(body) != 0 {
				t.Errorf("HEAD returned a body: %q", body)
			}
		})
	}
}

func TestTileJSONCurrentLayers(t *testing.T) {
	app := NewApp("")
	defer app.close()
	server := NewHttp(app)
	cache := t.TempDir()

	check := func(wantJSON string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, "http://example.com:8888/tilejson", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := server.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		var got, want []map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(wantJSON), &want); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("TileJSON = %#v, want %#v", got, want)
		}
	}

	check(`[]`)
	app.layers.Add(model.NewProxy(&model.LayerDescription{
		Key: "z", Name: "Z layer", MinZoom: 2, MaxZoom: 12,
	}, app.logger, cache))
	app.layers.Add(model.NewProxy(&model.LayerDescription{
		Key: "a +/слой", Name: "A layer", MaxZoom: 18, Tms: true,
	}, app.logger, cache))
	check(`[
		{"tilejson":"3.0.0","name":"A layer","tiles":["http://example.com:8888/tiles/a+%2B%2F%D1%81%D0%BB%D0%BE%D0%B9/{z}/{x}/{y}"],"minzoom":0,"maxzoom":18,"scheme":"xyz"},
		{"tilejson":"3.0.0","name":"Z layer","tiles":["http://example.com:8888/tiles/z/{z}/{x}/{y}"],"minzoom":2,"maxzoom":12,"scheme":"xyz"}
	]`)
	app.layers.Remove("a +/слой")
	check(`[{"tilejson":"3.0.0","name":"Z layer","tiles":["http://example.com:8888/tiles/z/{z}/{x}/{y}"],"minzoom":2,"maxzoom":12,"scheme":"xyz"}]`)
	app.layers.Clear()
	check(`[]`)
}
