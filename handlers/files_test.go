package handlers

import (
	"io"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MRegterschot/trackmania-server-fm/config"
	"github.com/MRegterschot/trackmania-server-fm/structs"
	"github.com/gofiber/fiber/v2"
)

func encodeSegments(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func TestServesFilesWithURLCharacters(t *testing.T) {
	root := t.TempDir()
	config.AppEnv = &structs.Env{UserDataPath: root}
	app := fiber.New()
	app.Get("/UserData/*", HandleListFiles)
	app.Get("/download", HandleDownload)

	for _, name := range []string{"#1 100% ü.Map.Gbx", "q?m&r.txt", "plain.txt"} {
		dir := filepath.Join(root, "Maps", "Odd #1 & 100%")
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644)
		rel := "/UserData/Maps/Odd #1 & 100%/" + name

		for route, target := range map[string]string{
			"file":     encodeSegments(rel),
			"download": "/download?path=" + url.QueryEscape(encodeSegments(rel)),
		} {
			res, err := app.Test(httptest.NewRequest("GET", target, nil))
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(res.Body)
			if res.StatusCode != 200 || string(body) != name {
				t.Errorf("%s %q: status %d, body %q", route, name, res.StatusCode, body)
			}
		}
	}
}
