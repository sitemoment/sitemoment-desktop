// SPDX-License-Identifier: AGPL-3.0-or-later
package smcli

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/cloud"
)

// The CLI delegates authenticated calls to the running app, which alone owns
// refresh-token rotation. Like the outreach bridge this uses a loopback socket
// and a private connect file, never passing account credentials to the CLI.
const relayFile = "seo-relay.json"

type relayConnect struct{ Endpoint, Token string }
type relayRequest struct {
	Token  string
	Method string
	Tool   string
	Params map[string]any
}
type relayAnswer struct {
	Data    json.RawMessage
	Error   string
	Code    string
	Credits *cloud.CreditsError
}
type relayAPI interface {
	Me(context.Context) (cloud.Me, error)
	Catalog(context.Context) ([]cloud.Tool, error)
	Quote(context.Context, string, map[string]any) (cloud.Quote, error)
	Data(context.Context, string, map[string]any) (cloud.DataResult, error)
}

// StartRelay exposes only public SEO calls and desktop login to local CLI clients.
func StartRelay(ctx context.Context, dir string, api relayAPI, login func(context.Context) error) (func(), error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		ln.Close()
		return nil, err
	}
	cfg := relayConnect{Endpoint: ln.Addr().String(), Token: hex.EncodeToString(key)}
	raw, _ := json.Marshal(cfg)
	path := filepath.Join(dir, relayFile)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		ln.Close()
		return nil, err
	}
	stop := func() {
		ln.Close()
		// An older app shutting down must not remove a newer app's connect file.
		if b, _ := os.ReadFile(path); string(b) == string(raw) {
			_ = os.Remove(path)
		}
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(6 * time.Minute))
				var req relayRequest
				if json.NewDecoder(io.LimitReader(conn, 1<<20)).Decode(&req) != nil || subtle.ConstantTimeCompare([]byte(req.Token), []byte(cfg.Token)) != 1 {
					return
				}
				callCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
				defer cancel()
				var data any
				var err error
				switch req.Method {
				case "me":
					data, err = api.Me(callCtx)
				case "catalog":
					data, err = api.Catalog(callCtx)
				case "quote":
					data, err = api.Quote(callCtx, req.Tool, req.Params)
				case "data":
					data, err = api.Data(callCtx, req.Tool, req.Params)
				case "connect":
					if login == nil {
						err = errors.New("请在设置 → SiteMoment 账号中登录")
					} else {
						err = login(callCtx)
					}
					if err == nil {
						data, err = api.Me(callCtx)
					}
				default:
					err = errors.New("未知 SEO 命令")
				}
				answer := relayAnswer{}
				if err == nil {
					answer.Data, err = json.Marshal(data)
				}
				if err != nil {
					answer.Error = err.Error()
					switch {
					case errors.Is(err, cloud.ErrSignedOut):
						answer.Code = "signed_out"
					case errors.Is(err, cloud.ErrDataUnavailable):
						answer.Code = "unavailable"
					case errors.Is(err, cloud.ErrDataUnsupported):
						answer.Code = "unsupported"
					}
					_ = errors.As(err, &answer.Credits)
				}
				_ = json.NewEncoder(conn).Encode(answer)
			}()
		}
	}()
	return stop, nil
}

type relayClient struct{ dir string }

func (c *relayClient) call(ctx context.Context, method, tool string, params map[string]any, out any) error {
	raw, err := os.ReadFile(filepath.Join(c.dir, relayFile))
	if err != nil {
		return errors.New("请先打开 SiteMoment 桌面应用，在设置 → SiteMoment 账号中登录")
	}
	var cfg relayConnect
	if json.Unmarshal(raw, &cfg) != nil {
		return errors.New("SiteMoment 本机连接信息无效，请重启应用")
	}
	host, _, err := net.SplitHostPort(cfg.Endpoint)
	if err != nil || host != "127.0.0.1" {
		return errors.New("SiteMoment 本机连接地址无效")
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", cfg.Endpoint)
	if err != nil {
		return errors.New("无法连接 SiteMoment，请保持桌面应用运行")
	}
	defer conn.Close()
	deadline := time.Now().Add(6 * time.Minute)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			conn.Close()
		case <-done:
		}
	}()
	if err := json.NewEncoder(conn).Encode(relayRequest{Token: cfg.Token, Method: method, Tool: tool, Params: params}); err != nil {
		return err
	}
	var answer relayAnswer
	if err := json.NewDecoder(io.LimitReader(conn, 8<<20)).Decode(&answer); err != nil {
		return fmt.Errorf("SiteMoment 未返回结果：%w", err)
	}
	if answer.Credits != nil {
		return answer.Credits
	}
	switch answer.Code {
	case "signed_out":
		return cloud.ErrSignedOut
	case "unavailable":
		return cloud.ErrDataUnavailable
	case "unsupported":
		return cloud.ErrDataUnsupported
	}
	if answer.Error != "" {
		return errors.New(answer.Error)
	}
	return json.Unmarshal(answer.Data, out)
}
func (c *relayClient) Me(ctx context.Context) (v cloud.Me, err error) {
	err = c.call(ctx, "me", "", nil, &v)
	return
}
func (c *relayClient) Catalog(ctx context.Context) (v []cloud.Tool, err error) {
	err = c.call(ctx, "catalog", "", nil, &v)
	return
}
func (c *relayClient) Quote(ctx context.Context, tool string, p map[string]any) (v cloud.Quote, err error) {
	err = c.call(ctx, "quote", tool, p, &v)
	return
}
func (c *relayClient) Data(ctx context.Context, tool string, p map[string]any) (v cloud.DataResult, err error) {
	err = c.call(ctx, "data", tool, p, &v)
	return
}
