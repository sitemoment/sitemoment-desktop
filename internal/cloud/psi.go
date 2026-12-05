// SPDX-License-Identifier: AGPL-3.0-or-later
package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// PSI fetches a free PageSpeed report through the signed-in SiteMoment relay.
// Lighthouse can take 90 seconds and its JSON is larger than other API results.
func (c *Client) PSI(ctx context.Context, url, strategy string) (raw json.RawMessage, cached bool, fetchedAt int64, err error) {
	if strategy != "desktop" {
		strategy = "mobile"
	}
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	var out struct {
		Data      json.RawMessage `json:"data"`
		Cached    bool            `json:"cached"`
		FetchedAt int64           `json:"fetched_at"`
	}
	err = c.authedWithOptions(ctx, http.MethodPost, "/v1/desktop/psi", map[string]string{"url": url, "strategy": strategy}, &out, requestOptions{bodyLimit: 8 << 20, timeout: 120 * time.Second})
	var ae *apiError
	if errors.As(err, &ae) {
		switch ae.Code {
		case "psi_daily_limit":
			err = errors.New("今日 PageSpeed 检测次数已达上限，请明天再试")
		case "psi_failed":
			err = fmt.Errorf("PageSpeed 检测失败：%s", ae.Message)
		case "upstream_rate_limited":
			err = errors.New("PageSpeed 上游请求过于频繁，请稍后再试")
		case "upstream_error":
			err = errors.New("PageSpeed 上游暂时不可用，请稍后再试")
		}
	}
	return out.Data, out.Cached, out.FetchedAt, err
}
