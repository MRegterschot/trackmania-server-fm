package handlers

import (
	"mime"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/MRegterschot/trackmania-server-fm/config"
	"github.com/MRegterschot/trackmania-server-fm/structs"
	"github.com/MRegterschot/trackmania-server-fm/utils"
	"github.com/gofiber/fiber/v2"
	"go.uber.org/zap"
)

// Handle files upload
func HandleUploadFiles(c *fiber.Ctx) error {
	form, err := c.MultipartForm()
	if err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid form data")
	}

	files := form.File["files"]
	if len(files) == 0 {
		return c.Status(fiber.StatusBadRequest).SendString("No files found")
	}

	paths := form.Value["paths[]"]
	if len(files) != len(paths) {
		return c.Status(fiber.StatusBadRequest).SendString("Number of files and paths do not match")
	}

	var errors []string
	var results []structs.FileEntry
	for i, file := range files {
		relativePath := paths[i]

		// If the path is a directory, append the file name
		if utils.IsProbablyDirectory(relativePath) {
			relativePath = path.Join(relativePath, filepath.Base(utils.DecodeUploadFilename(file.Filename)))
		}

		// Now safely construct the absolute destination path
		dest := filepath.Join(config.AppEnv.UserDataPath, filepath.Clean("/"+strings.TrimPrefix(relativePath, "/UserData/")))

		// Check if the path is in the UserData directory
		if !strings.HasPrefix(dest, config.AppEnv.UserDataPath) {
			errors = append(errors, "Invalid file path: "+file.Filename)
			continue
		}

		// Create the directory if it doesn't exist
		dir := filepath.Dir(dest)
		if err := os.MkdirAll(dir, os.ModePerm); err != nil {
			zap.L().Error("Error creating directory", zap.String("path", dest), zap.Error(err))
			errors = append(errors, "Failed to create directory: "+dest)
			continue
		}

		// Save the file to the destination
		if err := c.SaveFile(file, dest); err != nil {
			zap.L().Error("Error saving file", zap.String("path", dest), zap.Error(err))
			errors = append(errors, "Failed to save file: "+file.Filename)
			continue
		}

		zap.L().Info("File uploaded", zap.String("path", dest))

		// Add the file entry to the results
		fileInfo, err := os.Stat(dest)
		if err != nil {
			zap.L().Error("Error getting file info", zap.String("path", dest), zap.Error(err))
			errors = append(errors, "Failed to get file info: "+file.Filename)
			continue
		}

		results = append(results, structs.FileEntry{
			Name:         filepath.Base(dest),
			Path:         relativePath,
			IsDir:        false,
			Size:         utils.GetSizeIfFile(fileInfo),
			LastModified: fileInfo.ModTime().UTC(),
		})
	}

	if len(errors) > 0 {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Some files could not be uploaded",
			"errors":  errors,
		})
	}

	// Return the list of uploaded files
	return c.JSON(results)
}

// Handle file and directory deletion
func HandleDeleteFiles(c *fiber.Ctx) error {
	// Get the file or directory paths from the request
	var paths []string
	if err := c.BodyParser(&paths); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid request body")
	}

	if len(paths) == 0 {
		return c.Status(fiber.StatusBadRequest).SendString("No file paths provided")
	}

	var errors []string

	for _, path := range paths {
		// Set the destination path for the file or directory
		cleanPath := filepath.Join(config.AppEnv.UserDataPath, filepath.Clean("/"+strings.TrimPrefix(path, "/UserData/")))

		// Check if the path is in the UserData directory
		if !strings.HasPrefix(cleanPath, config.AppEnv.UserDataPath) {
			errors = append(errors, "Invalid file path: "+path)
			continue
		}

		// Check if the file or directory exists before trying to delete it
		if _, err := os.Stat(cleanPath); err != nil {
			if os.IsNotExist(err) {
				errors = append(errors, "File/Directory does not exist: "+path)
				continue
			}
			zap.L().Error("Error checking file existence", zap.Error(err))
			errors = append(errors, "Error checking file existence: "+path)
			continue
		}

		// Delete the file or directory
		if err := os.RemoveAll(cleanPath); err != nil {
			zap.L().Error("Error deleting file or directory", zap.String("path", cleanPath), zap.Error(err))
			errors = append(errors, "Failed to delete: "+path)
			continue
		}

		zap.L().Info("File/Directory deleted", zap.String("path", cleanPath))
	}

	// If there are any errors, return them
	if len(errors) > 0 {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Some files/directories could not be deleted",
			"errors":  errors,
		})
	}

	// Success message
	return c.SendString("Files/Directories deleted successfully")
}

// Handle file listing
func HandleListFiles(c *fiber.Ctx) error {
	encodedPath := c.Params("*")

	// Decode %20 and other URL-encoded characters
	relativePath, err := url.PathUnescape(encodedPath)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid path encoding")
	}

	absPath := filepath.Join(config.AppEnv.UserDataPath, filepath.Clean("/"+relativePath))

	// Prevent path traversal
	if !strings.HasPrefix(absPath, config.AppEnv.UserDataPath) {
		return c.Status(fiber.StatusForbidden).SendString("Invalid path")
	}

	info, err := os.Stat(absPath)
	if os.IsNotExist(err) {
		return c.Status(fiber.StatusNotFound).SendString("Path not found")
	} else if err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Error accessing path")
	}

	// If it's a file, serve the file
	if !info.IsDir() {
		return sendFile(c, absPath, info)
	}

	// If it's a directory, return JSON listing
	entries, err := os.ReadDir(absPath)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to read directory")
	}

	result := make([]structs.FileEntry, 0, len(entries))
	for _, entry := range entries {
		entryInfo, _ := entry.Info()
		result = append(result, structs.FileEntry{
			Name:         entry.Name(),
			Path:         filepath.Join("/UserData", relativePath, entry.Name()),
			IsDir:        entry.IsDir(),
			Size:         utils.GetSizeIfFile(entryInfo),
			LastModified: entryInfo.ModTime().UTC(),
		})
	}

	return c.JSON(result)
}

// Handle file text save
func HandleSaveFileText(c *fiber.Ctx) error {
	var text string
	if err := c.BodyParser(&text); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid request body")
	}

	encodedPath := c.Params("*")
	relativePath, err := url.PathUnescape(encodedPath)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid path encoding")
	}

	absPath := filepath.Join(config.AppEnv.UserDataPath, filepath.Clean("/"+relativePath))
	// Prevent path traversal
	if !strings.HasPrefix(absPath, config.AppEnv.UserDataPath) {
		return c.Status(fiber.StatusForbidden).SendString("Invalid path")
	}

	// Create the directory if it doesn't exist
	dir := filepath.Dir(absPath)

	if err := os.MkdirAll(dir, os.ModePerm); err != nil {
		zap.L().Error("Error creating directory", zap.String("path", dir), zap.Error(err))
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to create directory")
	}

	// Write the text to the file
	if err := os.WriteFile(absPath, []byte(text), 0644); err != nil {
		zap.L().Error("Error writing file", zap.String("path", absPath), zap.Error(err))
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to write file")
	}

	zap.L().Info("File saved", zap.String("path", absPath))
	return c.SendString("File saved successfully")
}

// Create a file or directory
func HandleCreateItem(c *fiber.Ctx) error {
	var item structs.CreateItemRequest
	if err := c.BodyParser(&item); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid request body")
	}

	// Decode %20 and other URL-encoded characters
	relativePath, err := url.PathUnescape(item.Path)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid path encoding")
	}

	absPath := filepath.Join(config.AppEnv.UserDataPath, filepath.Clean("/"+relativePath))

	// Prevent path traversal
	if !strings.HasPrefix(absPath, config.AppEnv.UserDataPath) {
		return c.Status(fiber.StatusForbidden).SendString("Invalid path")
	}

	// Check if the item already exists
	if _, err := os.Stat(absPath); !os.IsNotExist(err) {
		return c.Status(fiber.StatusConflict).SendString("Item already exists")
	}

	if item.IsDir {
		if err := os.MkdirAll(absPath, os.ModePerm); err != nil {
			zap.L().Error("Error creating directory", zap.String("path", absPath), zap.Error(err))
			return c.Status(fiber.StatusInternalServerError).SendString("Failed to create directory")
		}
	} else {
		// Ensure the parent directory exists
		dir := filepath.Dir(absPath)
		if err := os.MkdirAll(dir, os.ModePerm); err != nil {
			zap.L().Error("Error creating directory", zap.String("path", dir), zap.Error(err))
			return c.Status(fiber.StatusInternalServerError).SendString("Failed to create directory")
		}

		if err := os.WriteFile(absPath, []byte(item.Content), 0644); err != nil {
			zap.L().Error("Error creating file", zap.String("path", absPath), zap.Error(err))
			return c.Status(fiber.StatusInternalServerError).SendString("Failed to create file")
		}
	}

	// Create FileEntry for the created item
	fileInfo, err := os.Stat(absPath)
	if err != nil {
		zap.L().Error("Error getting file info", zap.String("path", absPath), zap.Error(err))
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to get file info")
	}

	result := structs.FileEntry{
		Name:         filepath.Base(absPath),
		Path:         filepath.Join("/UserData", relativePath),
		IsDir:        item.IsDir,
		Size:         utils.GetSizeIfFile(fileInfo),
		LastModified: fileInfo.ModTime().UTC(),
	}

	zap.L().Info("Item created", zap.String("path", absPath), zap.Bool("isDir", item.IsDir))
	return c.JSON(result)
}

// Resolves a UserData-relative path to an absolute one, or false if it escapes UserData
func resolveUserDataPath(relative string) (string, bool) {
	decoded, err := url.PathUnescape(relative)
	if err != nil {
		return "", false
	}

	abs := filepath.Join(config.AppEnv.UserDataPath, filepath.Clean("/"+strings.TrimPrefix(decoded, "/UserData")))
	if abs == filepath.Clean(config.AppEnv.UserDataPath) || !strings.HasPrefix(abs, config.AppEnv.UserDataPath+string(filepath.Separator)) {
		return "", false
	}
	return abs, true
}

// Move or rename files and directories; nothing is moved unless every item is valid
func HandleMoveItems(c *fiber.Ctx) error {
	var req structs.MoveItemsRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid request body")
	}

	if len(req.Items) == 0 {
		return c.Status(fiber.StatusBadRequest).SendString("No items provided")
	}

	type move struct{ from, to string }
	moves := make([]move, 0, len(req.Items))
	targets := map[string]bool{}

	for _, item := range req.Items {
		from, ok := resolveUserDataPath(item.From)
		if !ok {
			return c.Status(fiber.StatusForbidden).SendString("Invalid path: " + item.From)
		}
		to, ok := resolveUserDataPath(item.To)
		if !ok {
			return c.Status(fiber.StatusForbidden).SendString("Invalid path: " + item.To)
		}

		info, err := os.Stat(from)
		if err != nil {
			if os.IsNotExist(err) {
				return c.Status(fiber.StatusNotFound).SendString("Item does not exist: " + item.From)
			}
			return c.Status(fiber.StatusInternalServerError).SendString("Error accessing item: " + item.From)
		}

		if from == to {
			return c.Status(fiber.StatusBadRequest).SendString("Source and destination are the same: " + item.From)
		}
		if info.IsDir() && strings.HasPrefix(to, from+string(filepath.Separator)) {
			return c.Status(fiber.StatusBadRequest).SendString("Cannot move a directory into itself: " + item.From)
		}
		if _, err := os.Stat(to); !os.IsNotExist(err) {
			return c.Status(fiber.StatusConflict).SendString("Item already exists: " + item.To)
		}
		if targets[to] {
			return c.Status(fiber.StatusConflict).SendString("Duplicate destination: " + item.To)
		}

		targets[to] = true
		moves = append(moves, move{from, to})
	}

	results := make([]structs.FileEntry, 0, len(moves))
	for _, m := range moves {
		if err := os.MkdirAll(filepath.Dir(m.to), os.ModePerm); err != nil {
			zap.L().Error("Error creating directory", zap.String("path", filepath.Dir(m.to)), zap.Error(err))
			return c.Status(fiber.StatusInternalServerError).SendString("Failed to create directory")
		}

		if err := os.Rename(m.from, m.to); err != nil {
			zap.L().Error("Error moving item", zap.String("from", m.from), zap.String("to", m.to), zap.Error(err))
			return c.Status(fiber.StatusInternalServerError).SendString("Failed to move: " + filepath.Base(m.from))
		}

		zap.L().Info("Item moved", zap.String("from", m.from), zap.String("to", m.to))

		info, err := os.Stat(m.to)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).SendString("Failed to get file info")
		}

		rel, _ := filepath.Rel(config.AppEnv.UserDataPath, m.to)
		results = append(results, structs.FileEntry{
			Name:         filepath.Base(m.to),
			Path:         filepath.ToSlash(filepath.Join("/UserData", rel)),
			IsDir:        info.IsDir(),
			Size:         utils.GetSizeIfFile(info),
			LastModified: info.ModTime().UTC(),
		})
	}

	return c.JSON(results)
}

// Streams a file as is; c.SendFile treats the path as a URL and fails on #, ? and %
func sendFile(c *fiber.Ctx, absPath string, info os.FileInfo) error {
	f, err := os.Open(absPath)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Error opening file")
	}
	if contentType := mime.TypeByExtension(filepath.Ext(absPath)); contentType != "" {
		c.Set(fiber.HeaderContentType, contentType)
	} else {
		c.Set(fiber.HeaderContentType, fiber.MIMEOctetStream)
	}
	// fasthttp closes the file once the body is sent
	return c.SendStream(f, int(info.Size()))
}
