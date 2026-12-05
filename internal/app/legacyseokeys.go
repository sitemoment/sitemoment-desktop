// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"github.com/sitemoment/sitemoment-desktop/internal/secret"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// CleanupLegacySEOKeys retires BYOK credentials once, retrying next startup if
// the OS keychain is temporarily unavailable. No credential is read or logged.
func CleanupLegacySEOKeys(ctx context.Context, st *store.Store, secrets secret.Store) {
	const marker = "migration.seo-relay-keys"
	if done, _ := st.Setting(ctx, marker); done == "done" {
		return
	}
	ok := true
	for _, name := range []string{"seoapi:webcafe:token", "seoapi:brightdata:key", "psi:apikey"} {
		if err := secrets.Delete(name); err != nil {
			ok = false
		}
	}
	if ok {
		_ = st.SetSetting(ctx, marker, "done")
	}
}
