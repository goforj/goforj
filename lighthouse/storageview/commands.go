// Package storageview serves the Lighthouse storage browser and file downloads.
package storageview

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"sort"
	"strings"

	"github.com/goforj/goforj/lighthouse"
	"github.com/goforj/storage"
	"github.com/goforj/str/v2"
	"github.com/goforj/web"
)

const (
	lighthouseStoragePreviewMaxBytes  int64 = 2 << 20  // 2 MiB
	lighthouseStorageUploadMaxBytes   int64 = 10 << 20 // 10 MiB
	lighthouseStorageDownloadMaxBytes int64 = 32 << 20 // 32 MiB
)

// browser resolves live resources for each incoming command.
type browser struct{ Manager }

// Commands attaches the resource browser when the App has at least one available instance.
func Commands(m Manager) lighthouse.Capability {
	r := browser{m}
	return func(ctx context.Context, agent *lighthouse.Agent) {
		if len(r.storageDisks()) > 0 {
			agent.RegisterCapability("storage")
			agent.RegisterCommand("storage:list", func(cmd lighthouse.Command) (any, error) {
				params, err := lighthouse.Decode[struct {
					Disk   string  `json:"disk"`
					Path   string  `json:"path"`
					Offset int     `json:"offset"`
					Limit  int     `json:"limit"`
					Cursor *string `json:"cursor"`
				}](cmd)
				if err != nil {
					return nil, err
				}
				return r.storageListPayload(ctx, params.Disk, params.Path, params.Offset, params.Limit, params.Cursor)
			})
			agent.RegisterCommand("storage:get", func(cmd lighthouse.Command) (any, error) {
				params, err := lighthouse.Decode[struct {
					Disk string `json:"disk"`
					Path string `json:"path"`
				}](cmd)
				if err != nil {
					return nil, err
				}
				return r.storageDownloadPayload(ctx, params.Disk, params.Path)
			})
			agent.RegisterCommand("storage:url", func(cmd lighthouse.Command) (any, error) {
				params, err := lighthouse.Decode[struct {
					Disk string `json:"disk"`
					Path string `json:"path"`
				}](cmd)
				if err != nil {
					return nil, err
				}
				return r.storageURLPayload(ctx, params.Disk, params.Path)
			})
			agent.RegisterCommand("storage:put", func(cmd lighthouse.Command) (any, error) {
				params, err := lighthouse.Decode[struct {
					Disk        string `json:"disk"`
					Path        string `json:"path"`
					Data        []byte `json:"data"`
					ContentType string `json:"content_type"`
				}](cmd)
				if err != nil {
					return nil, err
				}
				return r.storagePutPayload(ctx, params.Disk, params.Path, params.Data)
			})
			agent.RegisterCommand("storage:mkdir", func(cmd lighthouse.Command) (any, error) {
				params, err := lighthouse.Decode[struct {
					Disk string `json:"disk"`
					Path string `json:"path"`
				}](cmd)
				if err != nil {
					return nil, err
				}
				return r.storageMkdirPayload(ctx, params.Disk, params.Path)
			})
			agent.RegisterCommand("storage:delete", func(cmd lighthouse.Command) (any, error) {
				params, err := lighthouse.Decode[struct {
					Disk  string `json:"disk"`
					Path  string `json:"path"`
					IsDir *bool  `json:"is_dir"`
				}](cmd)
				if err != nil {
					return nil, err
				}
				return r.storageDeletePayload(ctx, params.Disk, params.Path, params.IsDir)
			})
			agent.RegisterCommand("storage:move", func(cmd lighthouse.Command) (any, error) {
				params, err := lighthouse.Decode[struct {
					Disk  string `json:"disk"`
					From  string `json:"from"`
					To    string `json:"to"`
					IsDir *bool  `json:"is_dir"`
				}](cmd)
				if err != nil {
					return nil, err
				}
				return r.storageMovePayload(ctx, params.Disk, params.From, params.To, params.IsDir)
			})
		}
	}
}

type storageDiskInfo struct {
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	URLCapable bool   `json:"url_capable"`
	IsDefault  bool   `json:"is_default"`
}

type storageEntryInfo struct {
	Name         string `json:"name"`
	Path         string `json:"path"`
	Size         int64  `json:"size"`
	IsDir        bool   `json:"is_dir"`
	Downloadable bool   `json:"downloadable"`
	URLCapable   bool   `json:"url_capable"`
	Deletable    bool   `json:"deletable"`
}

// storageDisks projects the runtime manager into the bounded Lighthouse disk contract.
func (r browser) storageDisks() []storageDiskInfo {
	return storageDisks(r)
}

// storageDisks omits unavailable disks before advertising Storage capability to Lighthouse.
func storageDisks(manager Manager) []storageDiskInfo {
	if manager == nil {
		return nil
	}
	instances := manager.Instances()
	disks := make([]storageDiskInfo, 0, len(instances))
	for _, instance := range instances {
		if instance.Disk == nil {
			continue
		}
		disks = append(disks, storageDiskInfo{
			Name:       strings.TrimSpace(instance.Name),
			Driver:     strings.TrimSpace(instance.Driver),
			URLCapable: storageDriverSupportsPublicURL(instance.Driver),
			IsDefault:  instance.IsDefault,
		})
	}
	sort.Slice(disks, func(i, j int) bool {
		if disks[i].IsDefault != disks[j].IsDefault {
			return disks[i].IsDefault
		}
		return disks[i].Name < disks[j].Name
	})
	return disks
}

// storageListPayload returns one normalized directory page for the Lighthouse Storage browser.
func (r browser) storageListPayload(ctx context.Context, diskName string, rawPath string, offset int, limit int, cursor *string) (map[string]any, error) {
	selectedDisk, disk, err := resolveStorageDisk(r, diskName)
	if err != nil {
		return nil, err
	}
	currentPath, err := normalizeStoragePath(rawPath)
	if err != nil {
		return nil, err
	}
	var (
		entries    []storage.Entry
		hasMore    bool
		nextCursor *string
	)
	if offset < 0 {
		offset = 0
	}
	// An empty cursor requests the first provider page. An omitted cursor keeps offset paging.
	if cursor != nil {
		cursorLimit := limit
		if cursorLimit <= 0 {
			cursorLimit = 100
		}
		cursorLimit = min(cursorLimit, 1000)
		page, err := storage.ListCursorPage(ctx, disk, currentPath, *cursor, cursorLimit)
		switch {
		case err == nil:
			entries = page.Entries
			nextCursor = &page.NextCursor
			hasMore = page.NextCursor != ""
			offset = 0
			limit = cursorLimit
		case !errors.Is(err, storage.ErrUnsupported):
			return nil, err
		case *cursor != "":
			return nil, fmt.Errorf("storage: disk %q does not support cursor pagination", selectedDisk)
		}
	}
	if nextCursor == nil {
		if limit > 0 {
			page, err := storage.ListPage(ctx, disk, currentPath, offset, limit)
			if err != nil {
				return nil, err
			}
			entries = page.Entries
			hasMore = page.HasMore
			offset = page.Offset
			limit = page.Limit
		} else {
			entries, err = disk.List(ctx, currentPath)
			if err != nil {
				return nil, err
			}
		}
	}
	items := make([]storageEntryInfo, 0, len(entries))
	driver := driverNameForDisk(r, selectedDisk)
	for _, entry := range entries {
		name := path.Base(strings.TrimSuffix(entry.Path, "/"))
		if name == "." || name == "/" || name == "" {
			name = entry.Path
		}
		items = append(items, storageEntryInfo{
			Name:         name,
			Path:         entry.Path,
			Size:         entry.Size,
			IsDir:        entry.IsDir,
			Downloadable: !entry.IsDir,
			URLCapable:   !entry.IsDir && storageDriverSupportsPublicURL(driver),
			Deletable:    storageEntryDeletable(driver, entry),
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})
	return map[string]any{
		"disks":         r.storageDisks(),
		"current_disk":  selectedDisk,
		"path":          currentPath,
		"parent":        storageParentPath(currentPath),
		"offset":        offset,
		"limit":         limit,
		"has_more":      hasMore,
		"backend_paged": limit > 0,
		"next_cursor":   nextCursor,
		"entries":       items,
	}, nil
}

// storageDownloadPayload bounds preview reads so Lighthouse cannot load arbitrarily large files into memory.
func (r browser) storageDownloadPayload(ctx context.Context, diskName string, rawPath string) (map[string]any, error) {
	selectedDisk, disk, err := resolveStorageDisk(r, diskName)
	if err != nil {
		return nil, err
	}
	currentPath, err := normalizeStoragePath(rawPath)
	if err != nil {
		return nil, err
	}
	if currentPath == "" {
		return nil, fmt.Errorf("storage: path is required")
	}
	entry, err := storageStat(ctx, disk, currentPath)
	if err != nil {
		return nil, err
	}
	if entry.IsDir {
		return nil, fmt.Errorf("storage: cannot download directory %q", currentPath)
	}
	if entry.Size > lighthouseStoragePreviewMaxBytes {
		return nil, fmt.Errorf("storage: preview limit exceeded (%s > %s)", formatStorageBytes(entry.Size), formatStorageBytes(lighthouseStoragePreviewMaxBytes))
	}
	data, err := storage.GetWithLimit(ctx, disk, currentPath, lighthouseStoragePreviewMaxBytes)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"disk":         selectedDisk,
		"path":         currentPath,
		"name":         path.Base(currentPath),
		"size":         len(data),
		"content_type": http.DetectContentType(data),
		"data":         data,
	}, nil
}

// storageURLPayload resolves public URLs only for concrete files on capable drivers.
func (r browser) storageURLPayload(ctx context.Context, diskName string, rawPath string) (map[string]any, error) {
	selectedDisk, disk, err := resolveStorageDisk(r, diskName)
	if err != nil {
		return nil, err
	}
	currentPath, err := normalizeStoragePath(rawPath)
	if err != nil {
		return nil, err
	}
	if currentPath == "" {
		return nil, fmt.Errorf("storage: path is required")
	}
	entry, err := storageStat(ctx, disk, currentPath)
	if err != nil {
		return nil, err
	}
	if entry.IsDir {
		return nil, fmt.Errorf("storage: cannot resolve URL for directory %q", currentPath)
	}
	urlValue, err := storageURL(ctx, disk, currentPath)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"disk": selectedDisk,
		"path": currentPath,
		"url":  urlValue,
	}, nil
}

// storagePutPayload enforces the Lighthouse upload limit before writing through a selected disk.
func (r browser) storagePutPayload(ctx context.Context, diskName string, rawPath string, data []byte) (map[string]any, error) {
	selectedDisk, disk, err := resolveStorageDisk(r, diskName)
	if err != nil {
		return nil, err
	}
	currentPath, err := normalizeStoragePath(rawPath)
	if err != nil {
		return nil, err
	}
	if currentPath == "" {
		return nil, fmt.Errorf("storage: path is required")
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("storage: file contents are required")
	}
	if int64(len(data)) > lighthouseStorageUploadMaxBytes {
		return nil, fmt.Errorf("storage: upload limit exceeded (%s > %s)", formatStorageBytes(int64(len(data))), formatStorageBytes(lighthouseStorageUploadMaxBytes))
	}
	if err := storagePut(ctx, disk, currentPath, data); err != nil {
		return nil, err
	}
	entry, err := storageStat(ctx, disk, currentPath)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"disk": selectedDisk,
		"path": currentPath,
		"entry": storageEntryInfo{
			Name:         path.Base(currentPath),
			Path:         entry.Path,
			Size:         entry.Size,
			IsDir:        entry.IsDir,
			Downloadable: !entry.IsDir,
			URLCapable:   !entry.IsDir && storageDriverSupportsPublicURL(driverNameForDisk(r, selectedDisk)),
			Deletable:    storageEntryDeletable(driverNameForDisk(r, selectedDisk), entry),
		},
	}, nil
}

// storageDeletePayload rejects root deletion and returns the normalized deleted path.
func (r browser) storageDeletePayload(ctx context.Context, diskName string, rawPath string, isDir *bool) (map[string]any, error) {
	selectedDisk, disk, err := resolveStorageDisk(r, diskName)
	if err != nil {
		return nil, err
	}
	currentPath, err := normalizeStoragePath(rawPath)
	if err != nil {
		return nil, err
	}
	if currentPath == "" {
		return nil, fmt.Errorf("storage: path is required")
	}
	if isDir != nil {
		if err := checkStorageEntryType(ctx, disk, currentPath, *isDir); err != nil {
			return nil, err
		}
	}
	if err := storageDelete(ctx, disk, currentPath); err != nil {
		return nil, err
	}
	return map[string]any{
		"disk": selectedDisk,
		"path": currentPath,
	}, nil
}

// storageMkdirPayload creates a non-root directory and returns its backend metadata.
func (r browser) storageMkdirPayload(ctx context.Context, diskName string, rawPath string) (map[string]any, error) {
	selectedDisk, disk, err := resolveStorageDisk(r, diskName)
	if err != nil {
		return nil, err
	}
	currentPath, err := normalizeStoragePath(rawPath)
	if err != nil {
		return nil, err
	}
	if currentPath == "" {
		return nil, fmt.Errorf("storage: path is required")
	}
	if err := storageMakeDir(ctx, disk, currentPath); err != nil {
		return nil, err
	}
	entry, err := storageStat(ctx, disk, currentPath)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"disk": selectedDisk,
		"path": currentPath,
		"entry": storageEntryInfo{
			Name:         path.Base(currentPath),
			Path:         entry.Path,
			Size:         entry.Size,
			IsDir:        entry.IsDir,
			Downloadable: !entry.IsDir,
			URLCapable:   false,
			Deletable:    storageEntryDeletable(driverNameForDisk(r, selectedDisk), entry),
		},
	}, nil
}

// storageMovePayload validates both paths before moving an entry within one disk.
func (r browser) storageMovePayload(ctx context.Context, diskName string, rawFrom string, rawTo string, isDir *bool) (map[string]any, error) {
	selectedDisk, disk, err := resolveStorageDisk(r, diskName)
	if err != nil {
		return nil, err
	}
	fromPath, err := normalizeStoragePath(rawFrom)
	if err != nil {
		return nil, err
	}
	toPath, err := normalizeStoragePath(rawTo)
	if err != nil {
		return nil, err
	}
	if fromPath == "" || toPath == "" {
		return nil, fmt.Errorf("storage: source and destination paths are required")
	}
	if fromPath == toPath {
		return nil, fmt.Errorf("storage: destination path must differ from source path")
	}
	if isDir != nil {
		if err := checkStorageEntryType(ctx, disk, fromPath, *isDir); err != nil {
			return nil, err
		}
	}
	if err := storageMove(ctx, disk, fromPath, toPath); err != nil {
		return nil, err
	}
	movedEntry, err := storageStat(ctx, disk, toPath)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"disk": selectedDisk,
		"from": fromPath,
		"to":   toPath,
		"entry": storageEntryInfo{
			Name:         path.Base(toPath),
			Path:         movedEntry.Path,
			Size:         movedEntry.Size,
			IsDir:        movedEntry.IsDir,
			Downloadable: !movedEntry.IsDir,
			URLCapable:   !movedEntry.IsDir && storageDriverSupportsPublicURL(driverNameForDisk(r, selectedDisk)),
			Deletable:    storageEntryDeletable(driverNameForDisk(r, selectedDisk), movedEntry),
		},
	}, nil
}

// checkStorageEntryType catches S3 paths that resolve to a file when the user selected a folder.
func checkStorageEntryType(ctx context.Context, disk storage.Storage, path string, isDir bool) error {
	entry, err := storageStat(ctx, disk, path)
	if err != nil {
		return err
	}
	if entry.IsDir != isDir {
		return fmt.Errorf("storage: %q resolves to a different entry type", path)
	}
	return nil
}

// resolveStorageDisk selects the generated default or an exact named disk without hiding unavailable managers.
func resolveStorageDisk(manager Manager, name string) (string, storage.Storage, error) {
	if manager == nil {
		return "", nil, fmt.Errorf("storage: manager unavailable")
	}
	requested := str.Of(name).Trim().ToLower().String()
	instances := manager.Instances()
	if requested == "" {
		for _, instance := range instances {
			if instance.IsDefault && instance.Disk != nil {
				return strings.TrimSpace(instance.Name), instance.Disk, nil
			}
		}
	}
	for _, instance := range instances {
		if instance.Disk == nil {
			continue
		}
		candidate := str.Of(instance.Name).Trim().ToLower().String()
		if candidate == requested {
			return strings.TrimSpace(instance.Name), instance.Disk, nil
		}
	}
	return "", nil, fmt.Errorf("storage: disk %q not found", name)
}

// driverNameForDisk keeps Lighthouse capability hints aligned with the generated manager manifest.
func driverNameForDisk(manager Manager, name string) string {
	if manager == nil {
		return ""
	}
	requested := str.Of(name).Trim().ToLower().String()
	for _, instance := range manager.Instances() {
		if str.Of(instance.Name).Trim().ToLower().String() == requested {
			return strings.TrimSpace(instance.Driver)
		}
	}
	if requested == "" {
		for _, instance := range manager.Instances() {
			if instance.IsDefault {
				return strings.TrimSpace(instance.Driver)
			}
		}
	}
	return ""
}

// storageDriverSupportsPublicURL limits URL actions to drivers with generated public URL support.
func storageDriverSupportsPublicURL(driver string) bool {
	switch str.Of(driver).Trim().ToLower().String() {
	case "dropbox", "gcs", "rclone", "s3":
		return true
	default:
		return false
	}
}

// storageEntryDeletable keeps Lighthouse actions within each backend's safe deletion contract.
func storageEntryDeletable(driver string, entry storage.Entry) bool {
	return !entry.IsDir || !strings.EqualFold(strings.TrimSpace(driver), "dropbox")
}

// download serves bounded file downloads only when this App has a Storage manager.
func (s browser) download(r web.Context, diskName string, rawPath string) error {
	selectedDisk, disk, err := resolveStorageDisk(s, diskName)
	if err != nil {
		return r.JSON(http.StatusBadRequest, map[string]any{"error": err.Error()})
	}
	currentPath, err := normalizeStoragePath(rawPath)
	if err != nil {
		return r.JSON(http.StatusBadRequest, map[string]any{"error": err.Error()})
	}
	if currentPath == "" {
		return r.JSON(http.StatusBadRequest, map[string]any{"error": "storage: path is required"})
	}
	entry, err := storageStat(r.Request().Context(), disk, currentPath)
	if err != nil {
		return r.JSON(http.StatusNotFound, map[string]any{"error": err.Error()})
	}
	if entry.IsDir {
		return r.JSON(http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("storage: cannot download directory %q", currentPath)})
	}
	if entry.Size > lighthouseStorageDownloadMaxBytes {
		return r.JSON(http.StatusRequestEntityTooLarge, map[string]any{
			"error": fmt.Sprintf("storage: download limit exceeded (%s > %s)", formatStorageBytes(entry.Size), formatStorageBytes(lighthouseStorageDownloadMaxBytes)),
		})
	}
	data, err := storage.GetWithLimit(r.Request().Context(), disk, currentPath, lighthouseStorageDownloadMaxBytes)
	if errors.Is(err, storage.ErrTooLarge) {
		return r.JSON(http.StatusRequestEntityTooLarge, map[string]any{"error": err.Error()})
	}
	if err != nil {
		return r.JSON(http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
	contentType := http.DetectContentType(data)
	filename := path.Base(currentPath)
	r.ResponseWriter().Header().Set("Content-Type", contentType)
	r.ResponseWriter().Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	r.ResponseWriter().Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	r.ResponseWriter().Header().Set("X-Lighthouse-Storage-Disk", selectedDisk)
	return r.Blob(http.StatusOK, contentType, data)
}

// storageStat applies request context before reading backend metadata.
func storageStat(ctx context.Context, disk storage.Storage, currentPath string) (storage.Entry, error) {
	return disk.Stat(ctx, currentPath)
}

// storageURL applies request context before resolving a backend URL.
func storageURL(ctx context.Context, disk storage.Storage, currentPath string) (string, error) {
	return disk.URL(ctx, currentPath)
}

// storagePut applies request context before writing backend bytes.
func storagePut(ctx context.Context, disk storage.Storage, currentPath string, data []byte) error {
	return disk.Put(ctx, currentPath, data)
}

// storageMakeDir applies request context before creating a backend directory.
func storageMakeDir(ctx context.Context, disk storage.Storage, currentPath string) error {
	return disk.MakeDir(ctx, currentPath)
}

// storageDelete applies request context before deleting a backend entry.
func storageDelete(ctx context.Context, disk storage.Storage, currentPath string) error {
	return disk.Delete(ctx, currentPath)
}

// storageMove applies request context before moving a backend entry.
func storageMove(ctx context.Context, disk storage.Storage, fromPath string, toPath string) error {
	return disk.Move(ctx, fromPath, toPath)
}

// normalizeStoragePath confines Lighthouse operations to a disk-relative path.
func normalizeStoragePath(raw string) (string, error) {
	cleaned := path.Clean("/" + strings.TrimSpace(raw))
	cleaned = strings.TrimPrefix(cleaned, "/")
	if cleaned == "." {
		return "", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("storage: invalid path")
	}
	return cleaned, nil
}

// formatStorageBytes keeps Lighthouse size diagnostics compact and human-readable.
func formatStorageBytes(value int64) string {
	if value <= 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	size := float64(value)
	unit := 0
	for size >= 1024 && unit < len(units)-1 {
		size /= 1024
		unit++
	}
	if size >= 10 || unit == 0 {
		return fmt.Sprintf("%.0f %s", size, units[unit])
	}
	return fmt.Sprintf("%.1f %s", size, units[unit])
}

// storageParentPath derives the disk-relative parent used by browser navigation.
func storageParentPath(currentPath string) string {
	if currentPath == "" {
		return ""
	}
	parent := path.Dir("/" + currentPath)
	parent = strings.TrimPrefix(parent, "/")
	if parent == "." {
		return ""
	}
	return parent
}

// Download binds the authenticated streaming endpoint to the App's storage manager.
func Download(m Manager) func(web.Context, string, string) error { return browser{m}.download }
