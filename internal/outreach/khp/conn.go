// SPDX-License-Identifier: AGPL-3.0-or-later

// Package khp is a host-side client of the Kit Host Protocol, version 2, written from the
// published specification only (kition-sdk docs/platform/reference/kit-protocol.md and
// docs/platform/sets/files.md). It depends on the standard library alone so it can move out of
// OutreachDex unchanged.
package khp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
)

// MaxMessage is the largest message either side may send (section 2).
const MaxMessage = 64 << 20

// Handler answers requests the kit sends to the host (section 5.1). Returning an *Error sends
// that JSON-RPC error; any other error is sent as -32603.
type Handler func(ctx context.Context, method string, params json.RawMessage) (any, error)

// Conn is one JSON-RPC 2.0 connection over newline-delimited JSON. JSON-RPC is symmetric, so a
// Conn both sends requests and answers the kit's.
type Conn struct {
	rw      io.ReadWriteCloser
	writeMu sync.Mutex
	nextID  atomic.Int64

	mu      sync.Mutex
	pending map[int64]chan response
	closed  bool
	err     error

	handler Handler
	notify  func(method string, params json.RawMessage)
	done    chan struct{}
}

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

type response struct {
	result json.RawMessage
	err    error
}

// NewConn starts reading rw. handler serves the kit's requests (nil answers -32601); notify
// receives the kit's notifications (nil drops them).
func NewConn(rw io.ReadWriteCloser, handler Handler, notify func(string, json.RawMessage)) *Conn {
	c := &Conn{rw: rw, pending: map[int64]chan response{}, handler: handler, notify: notify, done: make(chan struct{})}
	go c.read()
	return c
}

// Done is closed when the connection ends; Err then says why.
func (c *Conn) Done() <-chan struct{} { return c.done }

func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *Conn) Close() error {
	c.fail(ErrClosed)
	return c.rw.Close()
}

// ErrClosed reports a request on, or interrupted by, a closed connection.
var ErrClosed = errors.New("khp: connection closed")

// Call sends a request and waits for its answer. When ctx ends first it sends $/cancelRequest
// and returns ctx's error.
func (c *Conn) Call(ctx context.Context, method string, params any, result any) error {
	id := c.nextID.Add(1)
	ch := make(chan response, 1)
	c.mu.Lock()
	if c.closed {
		err := c.err
		c.mu.Unlock()
		return err
	}
	c.pending[id] = ch
	c.mu.Unlock()
	raw, _ := json.Marshal(id)
	if err := c.send(message{ID: raw, Method: method, Params: encode(params)}); err != nil {
		c.drop(id)
		return err
	}
	select {
	case r := <-ch:
		if r.err != nil {
			return r.err
		}
		if result == nil || len(r.result) == 0 {
			return nil
		}
		return json.Unmarshal(r.result, result)
	case <-ctx.Done():
		c.drop(id)
		_ = c.Notify("$/cancelRequest", map[string]any{"id": id})
		return ctx.Err()
	}
}

// Notify sends a notification.
func (c *Conn) Notify(method string, params any) error {
	return c.send(message{Method: method, Params: encode(params)})
}

func encode(v any) json.RawMessage {
	if v == nil {
		return nil
	}
	if raw, ok := v.(json.RawMessage); ok {
		return raw
	}
	raw, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("khp: params do not encode: %v", err))
	}
	return raw
}

func (c *Conn) send(m message) error {
	m.JSONRPC = "2.0"
	line, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(line) >= MaxMessage {
		return fmt.Errorf("khp: message of %d bytes exceeds the 64 MiB limit", len(line))
	}
	// encoding/json escapes control characters, so the line holds no raw newline.
	line = append(line, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if _, err := c.rw.Write(line); err != nil {
		c.fail(err)
		return err
	}
	return nil
}

func (c *Conn) drop(id int64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func (c *Conn) fail(err error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed, c.err = true, err
	pending := c.pending
	c.pending = map[int64]chan response{}
	c.mu.Unlock()
	for _, ch := range pending {
		ch <- response{err: err}
	}
	close(c.done)
}

func (c *Conn) read() {
	r := bufio.NewReaderSize(c.rw, 1<<16)
	for {
		line, err := readLine(r)
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = ErrClosed
			}
			c.fail(err)
			return
		}
		line = bytes.TrimRight(line, "\r")
		if len(line) == 0 {
			continue
		}
		var m message
		if err := json.Unmarshal(line, &m); err != nil {
			_ = c.send(message{ID: json.RawMessage("null"), Error: &Error{Code: -32700, Message: "parse error"}})
			continue
		}
		switch {
		case m.Method != "" && len(m.ID) > 0:
			go c.serve(m)
		case m.Method != "":
			if c.notify != nil {
				c.notify(m.Method, m.Params)
			}
		default:
			var id int64
			if json.Unmarshal(m.ID, &id) != nil {
				continue
			}
			c.mu.Lock()
			ch := c.pending[id]
			delete(c.pending, id)
			c.mu.Unlock()
			if ch == nil {
				continue
			}
			if m.Error != nil {
				ch <- response{err: m.Error}
			} else {
				ch <- response{result: m.Result}
			}
		}
	}
}

func readLine(r *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		buf = append(buf, chunk...)
		if len(buf) > MaxMessage {
			return nil, fmt.Errorf("khp: incoming message exceeds the 64 MiB limit")
		}
		if err == nil {
			return buf[:len(buf)-1], nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return nil, err
		}
	}
}

func (c *Conn) serve(m message) {
	reply := message{ID: m.ID}
	if c.handler == nil {
		reply.Error = &Error{Code: -32601, Message: "method not found: " + m.Method}
	} else if result, err := c.handler(context.Background(), m.Method, m.Params); err != nil {
		var e *Error
		if errors.As(err, &e) {
			reply.Error = e
		} else {
			reply.Error = &Error{Code: -32603, Message: err.Error()}
		}
	} else {
		reply.Result = encode(result)
		if reply.Result == nil {
			reply.Result = json.RawMessage("{}")
		}
	}
	_ = c.send(reply)
}
