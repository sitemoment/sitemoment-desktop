// SPDX-License-Identifier: AGPL-3.0-or-later
package collect

import (
	"testing"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

func TestHumanDeadlineAvailableInEventsAndQueue(t *testing.T) {
	e := newRunner(t)
	e.loader.human = true
	var waiting RunView
	e.r.Emit = func(name string, data any) {
		if name != "collect:run" {
			return
		}
		v := data.(RunView)
		if v.Status != store.RunNeedHuman {
			return
		}
		waiting = v
		queue, err := e.r.Runs(ctx, store.RunNeedHuman, 50)
		if err != nil || len(queue) != 1 || queue[0].HumanDeadline != v.HumanDeadline {
			t.Fatalf("queue lost deadline: %+v, %v", queue, err)
		}
	}
	if _, err := e.r.Run(ctx, "builtin-one", map[string]any{"q": "captcha"}); err != nil {
		t.Fatal(err)
	}
	if waiting.ID == 0 || waiting.HumanDeadline != e.r.now().Add(2*time.Minute).Unix() {
		t.Fatalf("human event = %+v", waiting)
	}
	runs, err := e.r.Runs(ctx, "", 50)
	if err != nil || len(runs) != 1 || runs[0].HumanDeadline != 0 {
		t.Fatalf("completed run retained deadline: %+v, %v", runs, err)
	}
}
