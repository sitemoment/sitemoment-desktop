// Closing the main window (or quitting) asks the page first: Go sends "app:close-requested"
// (main.go requestClose). The page acknowledges at once, then the outreach module, when it is
// open, decides (unsaved editors and drafts, running Agent terminals) and quits itself if it
// may; otherwise the app quits straight away.
import { Events } from "@wailsio/runtime";
import { CloseService } from "../bindings/github.com/sitemoment/sitemoment-desktop/internal/app";

type Guard = () => void | Promise<void>;
let guard: Guard | null = null;
let deciding = false;

/** Lets guard decide whether the app may close; answers the function that removes it. */
export function setCloseGuard(next: Guard): () => void {
  guard = next;
  return () => {
    if (guard === next) guard = null;
  };
}

/** Answers the app's close requests; call once at startup. */
export function listenForClose(): () => void {
  return Events.On("app:close-requested", async () => {
    await Promise.resolve(CloseService.Acknowledge()).catch(() => {});
    if (deciding) return; // the question is already on screen
    if (!guard) {
      await CloseService.Quit();
      return;
    }
    deciding = true;
    try {
      await guard();
    } catch {
      // The guard reports its own errors; the app stays open.
    } finally {
      deciding = false;
    }
  });
}
