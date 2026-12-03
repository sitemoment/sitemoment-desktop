// SPDX-License-Identifier: AGPL-3.0-or-later

package app

// CloseService is the page's side of closing the app: closing the main window (or quitting)
// asks the page first ("app:close-requested"), because the outreach module may have unsaved
// editors or running Agent terminals. The page acknowledges at once, then quits when it may; an
// unanswered request quits after a few seconds, so a broken page can't keep the app open.
type CloseService struct {
	OnAck  func()
	OnQuit func()
}

// Acknowledge tells the app the page got the close request and is deciding.
func (s *CloseService) Acknowledge() { s.OnAck() }

// Quit closes the app.
func (s *CloseService) Quit() { s.OnQuit() }
