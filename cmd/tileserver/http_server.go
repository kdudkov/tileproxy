package main

import (
	"embed"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
	"github.com/gofiber/fiber/v3/middleware/logger"
	"github.com/gofiber/fiber/v3/middleware/redirect"
	"github.com/gofiber/fiber/v3/middleware/static"
	"github.com/gofiber/template/html/v2"

	"github.com/kdudkov/tileproxy/pkg/model"
)

//go:embed template/*
var templates embed.FS

//go:embed static/*
var embedDirStatic embed.FS

func NewHttp(app *App) *fiber.App {
	engine := html.NewFileSystem(http.FS(templates), ".html")
	engine.Delims("[[", "]]")

	f := fiber.New(fiber.Config{
		Views: engine,
	})

	f.Use(logger.New(logger.Config{
		Format: "[${ip}]:${port} ${status} - ${locals:username} ${method} ${path} ${queryParams}\n",
	}))

	f.Use(cors.New(cors.Config{
		AllowOrigins: []string{"*"},
	}))

	f.Use(redirect.New(redirect.Config{
		Rules: map[string]string{
			"/map": "/static/map.html",
		},
		StatusCode: 302,
	}))

	f.Get("/", getIndexHandler(app))
	f.Get("/layers", getLayersHandler(app))
	f.Get("/tilejson", getTileJSONHandler(app))
	f.Get("/tiles/:name/:zoom/:x/:y", getTileHandler(app))

	f.Use("/static", static.New("static", static.Config{
		FS: embedDirStatic,
	}))

	return f
}

func getIndexHandler(app *App) fiber.Handler {
	return func(c fiber.Ctx) error {
		d := fiber.Map{
			"version": getVersion(),
			"layers":  app.getLayers(c.BaseURL()),
		}

		return c.Render("template/index", d, "template/_header")
	}
}

func getLayersHandler(app *App) fiber.Handler {
	return func(c fiber.Ctx) error {
		return c.JSON(app.getLayers(c.BaseURL()))
	}
}

func getTileJSONHandler(app *App) fiber.Handler {
	return func(c fiber.Ctx) error {
		layers := app.getLayers(c.BaseURL())
		result := make([]fiber.Map, 0, len(layers))
		for _, layer := range layers {
			result = append(result, fiber.Map{
				"tilejson": "3.0.0",
				"name":     layer["name"],
				"tiles":    []any{layer["url"]},
				"minzoom":  layer["min_zoom"],
				"maxzoom":  layer["max_zoom"],
				"scheme":   "xyz",
			})
		}
		return c.JSON(result)
	}
}

func (app *App) getLayers(base string) []map[string]any {
	r := make([]map[string]any, 0)

	app.layers.All(func(c model.Source) bool {
		ld := make(map[string]any)
		ld["url"] = base + "/tiles/" + url.QueryEscape(c.GetKey()) + "/{z}/{x}/{y}"
		ld["min_zoom"] = c.GetMinZoom()
		ld["max_zoom"] = c.GetMaxZoom()
		ld["name"] = c.GetName()
		ld["file"] = c.IsFile()
		r = append(r, ld)

		return true
	})

	slices.SortFunc(r, func(a, b map[string]any) int {
		return strings.Compare(fmt.Sprintf("%v", a["name"]), fmt.Sprintf("%v", b["name"]))
	})

	return r
}

func getTileHandler(app *App) fiber.Handler {
	return func(c fiber.Ctx) error {
		var err error
		var zoom, x, y int

		name, _ := url.QueryUnescape(c.Params("name"))

		if zoom, err = strconv.Atoi(c.Params("zoom")); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "error: invalid zoom value")
		}

		if x, err = strconv.Atoi(c.Params("x")); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "error: invalid x value")
		}

		if y, err = strconv.Atoi(c.Params("y")); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "error: invalid y value")
		}

		layer, release := app.layers.Acquire(name)
		defer release()

		if layer == nil {
			return fiber.NewError(fiber.StatusNotFound, fmt.Sprintf("layer %s is not found", name))
		}

		ct, data, err := layer.GetTile(c.RequestCtx(), zoom, x, y)

		if err != nil {
			app.logger.Error("error getting tile", "error", err)
			return fiber.NewError(fiber.StatusNotFound, "error getting tile")
		}

		if data != nil {
			c.Set("Content-Type", ct)
			_, err1 := c.Write(data)
			if err1 != nil {
				app.logger.Error("error writing response", "error", err1)
			}

			return err1
		}

		return fiber.ErrNotFound
	}
}
