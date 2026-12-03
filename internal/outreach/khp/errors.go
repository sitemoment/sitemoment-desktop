// SPDX-License-Identifier: AGPL-3.0-or-later

package khp

import (
	"encoding/json"
	"fmt"
)

// Error is a JSON-RPC error. Kit errors carry a stable data.reason (section 10).
type Error struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *Error) Error() string {
	if r := e.Reason(); r != "" {
		return fmt.Sprintf("khp: %s (%d %s)", e.Message, e.Code, r)
	}
	return fmt.Sprintf("khp: %s (%d)", e.Message, e.Code)
}

// Reason is data.reason, or "".
func (e *Error) Reason() string {
	var d struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(e.Data, &d)
	return d.Reason
}

// HostError builds an error the host answers to a kit's request.
func HostError(code int, reason, message string) *Error {
	data, _ := json.Marshal(map[string]string{"reason": reason})
	return &Error{Code: code, Message: message, Data: data}
}

// Error codes of section 10 that a host answers to files.* requests.
const (
	CodeIOError        = -32013
	CodeFileNotGranted = -32014
	CodeFileConflict   = -32015
	CodeAlreadyCommit  = -32016
	CodeUnsavedEdits   = -32017
	CodeFileNotAllowed = -32018
)
