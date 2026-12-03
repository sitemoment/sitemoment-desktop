// SPDX-License-Identifier: AGPL-3.0-or-later

package secret

import "errors"

// Prefixed keeps a feature's secrets apart from the rest of Store: every key gets Prefix.
type Prefixed struct {
	Store  Store
	Prefix string
}

func (p Prefixed) Get(key string) (string, error) { return p.Store.Get(p.Prefix + key) }
func (p Prefixed) Set(key, value string) error    { return p.Store.Set(p.Prefix+key, value) }
func (p Prefixed) Delete(key string) error        { return p.Store.Delete(p.Prefix + key) }

// Migrating reads a secret Store doesn't have yet from Legacy (where an earlier app kept it),
// moves it into Store and removes it from Legacy. Writes and deletes go to Store; a delete also
// removes the legacy copy, so a secret the person removed doesn't come back.
type Migrating struct {
	Store  Store
	Legacy Store
}

func (m Migrating) Get(key string) (string, error) {
	v, err := m.Store.Get(key)
	if !errors.Is(err, ErrNotFound) || m.Legacy == nil {
		return v, err
	}
	v, err = m.Legacy.Get(key)
	if err != nil {
		return "", err
	}
	if err := m.Store.Set(key, v); err != nil {
		return v, nil // still usable; the next read tries the move again
	}
	m.Legacy.Delete(key)
	return v, nil
}

func (m Migrating) Set(key, value string) error { return m.Store.Set(key, value) }

func (m Migrating) Delete(key string) error {
	if err := m.Store.Delete(key); err != nil {
		return err
	}
	if m.Legacy != nil {
		return m.Legacy.Delete(key)
	}
	return nil
}
