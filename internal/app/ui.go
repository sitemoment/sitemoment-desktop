// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// UIService persists non-secret UI preferences, isolated from application settings.
type UIService struct{ Store *store.Store }

var uiKey = regexp.MustCompile(`^ui\.[a-zA-Z0-9_.-]{1,64}$`)

func (s *UIService) Load(ctx context.Context, keys []string) (map[string]string, error) {
	if len(keys) > 64 {
		return nil, fmt.Errorf("too many UI settings")
	}
	for _, key := range keys {
		if !uiKey.MatchString(key) {
			return nil, fmt.Errorf("invalid UI setting key")
		}
	}
	values := make(map[string]string, len(keys))
	for _, key := range keys {
		value, err := s.Store.Setting(ctx, key)
		if err != nil {
			return nil, err
		}
		values[key] = value
	}
	return values, nil
}

// Save writes one UI snapshot atomically; empty values remove preferences.
func (s *UIService) Save(ctx context.Context, values map[string]string) error {
	if len(values) > 64 {
		return fmt.Errorf("too many UI settings")
	}
	size := 0
	for key, value := range values {
		size += len(value)
		if !uiKey.MatchString(key) {
			return fmt.Errorf("invalid UI setting key")
		}
		if value != "" && !json.Valid([]byte(value)) {
			return fmt.Errorf("invalid UI setting JSON")
		}
	}
	if size > 1024*1024 {
		return fmt.Errorf("UI settings too large")
	}
	return s.Store.SetSettings(ctx, values)
}
