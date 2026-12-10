// Package cacheview exposes live cache stores to the Lighthouse console.
package cacheview

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/goforj/cache"
	"github.com/goforj/cache/cachecore"
	"github.com/goforj/goforj/lighthouse"
)

const (
	lighthouseCachePreviewMaxBytes int64 = 1 << 20 // 1 MiB
)

// browser resolves live resources for each incoming command.
type browser struct{ Manager }

// Commands attaches the resource browser when the App has at least one available instance.
func Commands(m Manager) lighthouse.Capability {
	r := browser{m}
	return func(ctx context.Context, agent *lighthouse.Agent) {
		if len(r.cacheStores()) > 0 {
			agent.RegisterCapability("cache")
			agent.RegisterCommand("cache:list", func(cmd lighthouse.Command) (any, error) {
				params, err := lighthouse.Decode[struct {
					Store  string `json:"store"`
					Query  string `json:"query"`
					Prefix string `json:"prefix"`
					Offset int    `json:"offset"`
					Limit  int    `json:"limit"`
				}](cmd)
				if err != nil {
					return nil, err
				}
				query := strings.TrimSpace(params.Query)
				if query == "" {
					query = strings.TrimSpace(params.Prefix)
				}
				return r.cacheListPayload(ctx, params.Store, query, params.Offset, params.Limit)
			})
			agent.RegisterCommand("cache:get", func(cmd lighthouse.Command) (any, error) {
				params, err := lighthouse.Decode[struct {
					Store string `json:"store"`
					Key   string `json:"key"`
				}](cmd)
				if err != nil {
					return nil, err
				}
				return r.cacheGetPayload(ctx, params.Store, params.Key)
			})
			agent.RegisterCommand("cache:delete", func(cmd lighthouse.Command) (any, error) {
				params, err := lighthouse.Decode[struct {
					Store string `json:"store"`
					Key   string `json:"key"`
				}](cmd)
				if err != nil {
					return nil, err
				}
				return r.cacheDeletePayload(ctx, params.Store, params.Key)
			})
			agent.RegisterCommand("cache:set", func(cmd lighthouse.Command) (any, error) {
				params, err := lighthouse.Decode[struct {
					Store      string `json:"store"`
					Key        string `json:"key"`
					Data       string `json:"data"`
					TTLSeconds int    `json:"ttl_seconds"`
				}](cmd)
				if err != nil {
					return nil, err
				}
				return r.cacheSetPayload(ctx, params.Store, params.Key, []byte(params.Data), params.TTLSeconds)
			})
		}
	}
}

type cacheStoreInfo struct {
	Name        string `json:"name"`
	Driver      string `json:"driver"`
	Inspectable bool   `json:"inspectable"`
	CanRead     bool   `json:"can_read"`
	CanDelete   bool   `json:"can_delete"`
	CanTTL      bool   `json:"can_ttl"`
	IsDefault   bool   `json:"is_default"`
}

type cacheEntryInfo struct {
	Key       string `json:"key"`
	Size      int64  `json:"size"`
	ExpiresAt int64  `json:"expires_at,omitempty"`
}

// cacheStores projects the runtime manager into the bounded Lighthouse store contract.
func (r browser) cacheStores() []cacheStoreInfo {
	return cacheStores(r)
}

// cacheStores omits unavailable stores before advertising Cache capability to Lighthouse.
func cacheStores(manager Manager) []cacheStoreInfo {
	if manager == nil {
		return nil
	}
	instances := manager.Instances()
	stores := make([]cacheStoreInfo, 0, len(instances))
	for _, instance := range instances {
		if instance.Store == nil {
			continue
		}
		inspector, inspectable := instance.Store.Inspector()
		caps := cachecore.InspectorCapabilities{
			CanRead:   true,
			CanDelete: true,
		}
		if inspectable {
			caps = inspector.Capabilities()
		}
		stores = append(stores, cacheStoreInfo{
			Name:        strings.TrimSpace(instance.Name),
			Driver:      strings.TrimSpace(string(instance.Store.Driver())),
			Inspectable: inspectable,
			CanRead:     caps.CanRead,
			CanDelete:   caps.CanDelete,
			CanTTL:      caps.CanTTL,
			IsDefault:   instance.IsDefault,
		})
	}
	sort.Slice(stores, func(i, j int) bool {
		if stores[i].IsDefault != stores[j].IsDefault {
			return stores[i].IsDefault
		}
		return stores[i].Name < stores[j].Name
	})
	return stores
}

// cacheListPayload returns one bounded cache entry page for Lighthouse.
func (r browser) cacheListPayload(ctx context.Context, storeName string, query string, offset int, limit int) (map[string]any, error) {
	selectedStore, cacheStore, err := resolveCacheStore(r, storeName)
	if err != nil {
		return nil, err
	}
	stores := r.cacheStores()
	inspector, ok := cacheStore.Inspector()
	if !ok {
		return map[string]any{
			"stores":        stores,
			"current_store": selectedStore,
			"query":         strings.TrimSpace(query),
			"inspectable":   false,
			"entries":       []cacheEntryInfo{},
		}, nil
	}
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 100
	}
	page, err := inspector.ListPage(ctx, cachecore.ListPageOptions{
		Query:  strings.TrimSpace(query),
		Cursor: cachecore.EncodeOffsetCursor(offset),
		Limit:  limit,
	})
	if err != nil {
		return nil, err
	}
	entries := make([]cacheEntryInfo, 0, len(page.Entries))
	for _, entry := range page.Entries {
		item := cacheEntryInfo{
			Key:  entry.Key,
			Size: int64(entry.SizeBytes),
		}
		if entry.ExpiresAt != nil {
			item.ExpiresAt = *entry.ExpiresAt
		}
		entries = append(entries, item)
	}
	return map[string]any{
		"stores":        stores,
		"current_store": selectedStore,
		"query":         strings.TrimSpace(query),
		"inspectable":   true,
		"offset":        offset,
		"limit":         limit,
		"has_more":      page.HasMore,
		"entries":       entries,
	}, nil
}

// cacheGetPayload bounds cache previews so Lighthouse cannot load arbitrarily large values into memory.
func (r browser) cacheGetPayload(ctx context.Context, storeName string, key string) (map[string]any, error) {
	selectedStore, cacheStore, err := resolveCacheStore(r, storeName)
	if err != nil {
		return nil, err
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, fmt.Errorf("cache: key is required")
	}
	body, ok, err := cacheStore.GetBytes(ctx, key)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("cache: key %q not found in store %q", key, selectedStore)
	}
	if int64(len(body)) > lighthouseCachePreviewMaxBytes {
		return nil, fmt.Errorf("cache preview exceeds %d bytes", lighthouseCachePreviewMaxBytes)
	}
	return map[string]any{
		"store": selectedStore,
		"key":   key,
		"data":  body,
	}, nil
}

// cacheDeletePayload deletes one explicitly selected cache key.
func (r browser) cacheDeletePayload(ctx context.Context, storeName string, key string) (map[string]any, error) {
	selectedStore, cacheStore, err := resolveCacheStore(r, storeName)
	if err != nil {
		return nil, err
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, fmt.Errorf("cache: key is required")
	}
	if err := cacheStore.Delete(ctx, key); err != nil {
		return nil, err
	}
	return map[string]any{
		"store":   selectedStore,
		"key":     key,
		"deleted": true,
	}, nil
}

// cacheSetPayload writes one explicitly selected cache key with an optional TTL.
func (r browser) cacheSetPayload(ctx context.Context, storeName string, key string, data []byte, ttlSeconds int) (map[string]any, error) {
	selectedStore, cacheStore, err := resolveCacheStore(r, storeName)
	if err != nil {
		return nil, err
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, fmt.Errorf("cache: key is required")
	}
	var ttl time.Duration
	if ttlSeconds > 0 {
		ttl = time.Duration(ttlSeconds) * time.Second
	}
	if err := cacheStore.SetBytes(ctx, key, data, ttl); err != nil {
		return nil, err
	}
	return map[string]any{
		"store": selectedStore,
		"key":   key,
		"set":   true,
	}, nil
}

// resolveCacheStore normalizes the default store name and rejects stores absent from this App.
func resolveCacheStore(manager Manager, storeName string) (string, *cache.Cache, error) {
	if manager == nil {
		return "", nil, fmt.Errorf("cache: manager unavailable")
	}
	selected := strings.TrimSpace(storeName)
	if selected == "" {
		selected = "default"
	}
	store := manager.Named(selected)
	if store == nil {
		return "", nil, fmt.Errorf("cache: store %q not found", selected)
	}
	return selected, store, nil
}
