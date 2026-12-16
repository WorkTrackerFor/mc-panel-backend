package api

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	maxArchiveEntries      = 10000
	maxArchiveUncompressed = uint64(2 << 30)
)

type archiveEntry struct {
	file *zip.File
	rel  string
	dir  bool
}

func (a *API) extractArchive(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		fail(w, 405, "METHOD_NOT_ALLOWED", "Method not allowed")
		return
	}
	var input struct {
		Path        string `json:"path"`
		Destination string `json:"destination"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&input); err != nil || input.Path == "" {
		fail(w, 400, "BAD_JSON", "A ZIP file path is required")
		return
	}
	archivePath, err := a.resolve(input.Path)
	if err != nil {
		fail(w, 400, "INVALID_PATH", err.Error())
		return
	}
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		fail(w, 400, "INVALID_ARCHIVE", "Could not open ZIP archive: "+err.Error())
		return
	}
	defer reader.Close()

	destination := input.Destination
	if destination == "" {
		destination = filepath.Dir(input.Path)
		if destination == "." {
			destination = ""
		}
	}
	destRoot, err := a.resolve(destination)
	if err != nil {
		fail(w, 400, "INVALID_PATH", err.Error())
		return
	}

	entries := make([]archiveEntry, 0, len(reader.File))
	seen := make(map[string]struct{}, len(reader.File))
	var total uint64
	for _, file := range reader.File {
		if len(entries) >= maxArchiveEntries {
			fail(w, 400, "ARCHIVE_TOO_LARGE", "ZIP contains too many entries")
			return
		}
		if strings.ContainsAny(file.Name, "\\\\\x00") {
			fail(w, 400, "UNSAFE_ARCHIVE_PATH", "ZIP contains an unsafe file path")
			return
		}
		name := strings.TrimSuffix(file.Name, "/")
		clean := path.Clean(name)
		if name == "" || clean == "." {
			continue
		}
		if path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") {
			fail(w, 400, "UNSAFE_ARCHIVE_PATH", "ZIP contains a path outside the server directory")
			return
		}
		rel := filepath.FromSlash(clean)
		if filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" {
			fail(w, 400, "UNSAFE_ARCHIVE_PATH", "ZIP contains an absolute path")
			return
		}
		if _, exists := seen[clean]; exists {
			fail(w, 400, "DUPLICATE_ARCHIVE_PATH", "ZIP contains duplicate paths")
			return
		}
		seen[clean] = struct{}{}
		mode := file.Mode()
		if mode&os.ModeSymlink != 0 || (!mode.IsDir() && mode&os.ModeType != 0) {
			fail(w, 400, "UNSAFE_ARCHIVE_ENTRY", "ZIP symlinks and special files are not extracted")
			return
		}
		isDir := file.FileInfo().IsDir()
		if !isDir {
			if file.UncompressedSize64 > maxArchiveUncompressed-total {
				fail(w, 400, "ARCHIVE_TOO_LARGE", "ZIP expands beyond the 2 GiB safety limit")
				return
			}
			total += file.UncompressedSize64
		}
		if _, err := a.resolve(filepath.Join(destination, rel)); err != nil {
			fail(w, 400, "UNSAFE_ARCHIVE_PATH", err.Error())
			return
		}
		entries = append(entries, archiveEntry{file: file, rel: rel, dir: isDir})
	}

	createdDirs := make([]string, 0)
	if err := ensureExtractDirs(destRoot, a.cfg.ServerDir, &createdDirs); err != nil {
		fail(w, 400, "EXTRACT_FAILED", err.Error())
		return
	}
	rollbackDirs := func() {
		for i := len(createdDirs) - 1; i >= 0; i-- {
			_ = os.Remove(createdDirs[i])
		}
	}
	info, err := os.Stat(destRoot)
	if err != nil || !info.IsDir() {
		rollbackDirs()
		fail(w, 400, "INVALID_DESTINATION", "Extraction destination is not a directory")
		return
	}
	stage, err := os.MkdirTemp(destRoot, ".mc-panel-extract-")
	if err != nil {
		rollbackDirs()
		fail(w, 500, "EXTRACT_FAILED", err.Error())
		return
	}
	defer os.RemoveAll(stage)
	for _, entry := range entries {
		stagePath := filepath.Join(stage, entry.rel)
		if entry.dir {
			if err := os.MkdirAll(stagePath, 0700); err != nil {
				rollbackDirs()
				fail(w, 400, "EXTRACT_FAILED", err.Error())
				return
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(stagePath), 0700); err != nil {
			rollbackDirs()
			fail(w, 400, "EXTRACT_FAILED", err.Error())
			return
		}
		src, err := entry.file.Open()
		if err != nil {
			rollbackDirs()
			fail(w, 400, "EXTRACT_FAILED", err.Error())
			return
		}
		dst, err := os.OpenFile(stagePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			_ = src.Close()
			rollbackDirs()
			fail(w, 400, "EXTRACT_FAILED", err.Error())
			return
		}
		written, copyErr := io.Copy(dst, io.LimitReader(src, int64(entry.file.UncompressedSize64)+1))
		srcCloseErr := src.Close()
		dstCloseErr := dst.Close()
		if copyErr == nil && written != int64(entry.file.UncompressedSize64) {
			copyErr = fmt.Errorf("ZIP entry %q did not match its declared size", entry.file.Name)
		}
		if copyErr == nil {
			copyErr = srcCloseErr
		}
		if copyErr == nil {
			copyErr = dstCloseErr
		}
		if copyErr != nil {
			rollbackDirs()
			fail(w, 400, "EXTRACT_FAILED", copyErr.Error())
			return
		}
	}

	for _, entry := range entries {
		if entry.dir {
			continue
		}
		target := filepath.Join(destRoot, entry.rel)
		if _, err := os.Lstat(target); err == nil {
			rollbackDirs()
			fail(w, 409, "EXTRACT_CONFLICT", fmt.Sprintf("File already exists: %s", filepath.ToSlash(filepath.Join(destination, entry.rel))))
			return
		} else if !errors.Is(err, os.ErrNotExist) {
			rollbackDirs()
			fail(w, 400, "EXTRACT_FAILED", err.Error())
			return
		}
	}

	createdFiles := make([]string, 0)
	rollback := func() {
		for _, name := range createdFiles {
			_ = os.Remove(name)
		}
		rollbackDirs()
	}
	for _, entry := range entries {
		target := filepath.Join(destRoot, entry.rel)
		if entry.dir {
			if err := ensureExtractDirs(target, a.cfg.ServerDir, &createdDirs); err != nil {
				rollback()
				fail(w, 400, "EXTRACT_FAILED", err.Error())
				return
			}
			continue
		}
		if err := ensureExtractDirs(filepath.Dir(target), a.cfg.ServerDir, &createdDirs); err != nil {
			rollback()
			fail(w, 400, "EXTRACT_FAILED", err.Error())
			return
		}
		src, err := os.Open(filepath.Join(stage, entry.rel))
		if err != nil {
			rollback()
			fail(w, 500, "EXTRACT_FAILED", err.Error())
			return
		}
		dst, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			_ = src.Close()
			rollback()
			fail(w, 409, "EXTRACT_CONFLICT", err.Error())
			return
		}
		createdFiles = append(createdFiles, target)
		_, copyErr := io.Copy(dst, src)
		srcCloseErr := src.Close()
		dstCloseErr := dst.Close()
		if copyErr == nil {
			copyErr = srcCloseErr
		}
		if copyErr == nil {
			copyErr = dstCloseErr
		}
		if copyErr != nil {
			rollback()
			fail(w, 500, "EXTRACT_FAILED", copyErr.Error())
			return
		}
	}
	ok(w, map[string]any{"extracted": len(createdFiles), "destination": filepath.ToSlash(destination)})
}

func ensureExtractDirs(dir, serverRoot string, created *[]string) error {
	root, err := filepath.Abs(serverRoot)
	if err != nil {
		return err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	if dir != root && !strings.HasPrefix(dir, root+string(os.PathSeparator)) {
		return errors.New("directory escapes the server root")
	}
	missing := make([]string, 0)
	for current := dir; current != root; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return fmt.Errorf("not a safe directory: %s", current)
			}
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		missing = append(missing, current)
	}
	for i := len(missing) - 1; i >= 0; i-- {
		if err := os.Mkdir(missing[i], 0700); err != nil {
			if !errors.Is(err, os.ErrExist) {
				return err
			}
			info, statErr := os.Lstat(missing[i])
			if statErr != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return fmt.Errorf("not a safe directory: %s", missing[i])
			}
			continue
		}
		*created = append(*created, missing[i])
	}
	return nil
}
