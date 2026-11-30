// SPDX-License-Identifier: AGPL-3.0-or-later
package mxdp

import (
	"context"
	"time"
)

// SetSleep replaces c's wait between attempts.
func SetSleep(c *Client, f func(context.Context, time.Duration) error) { c.sleep = f }

// SetMaxBody lowers the body cap; the returned func restores it.
func SetMaxBody(n int64) func() {
	old := maxBody
	maxBody = n
	return func() { maxBody = old }
}
