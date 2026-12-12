// Copy and paste in the terminal with the keys of a terminal: Ctrl+Shift+C and Ctrl+Shift+V (Ctrl+C is the program's interrupt, so it cannot be
// copy). The text goes through the operating system's clipboard, read and written by the application (not by the page, which a webview may ask
// to allow), and through the paste guard (paste-guard.js): what is copied here is what a paste may bring, and a paste of anything else is stopped
// and reported as the guard reports one that came by the keys Ctrl+V or the menu. The report says where and how big, never what.

// The chord a key event is, if it is one of the two: "copy" or "paste". Only the key going down is one; the code of the key is read, so that a
// keyboard layout that puts C or V elsewhere is still the keys the student sees written.
export function clipboardChord(event) {
  if (!event?.ctrlKey || !event.shiftKey || event.altKey || event.metaKey) return null;
  if (event.code === 'KeyC' || (!event.code && event.key?.toLowerCase() === 'c')) return 'copy';
  if (event.code === 'KeyV' || (!event.code && event.key?.toLowerCase() === 'v')) return 'paste';
  return null;
}

const size = text => new TextEncoder().encode(text ?? '').length;

// What the terminal uses: read() and write(text) are the application's clipboard (promises), guard is the PasteGuard of the window and blocked
// the function that tells the instructor (the one guardWindow is given).
export function terminalClipboard({ guard, blocked, read, write }) {
  return {
    // Puts the text on the clipboard and lets pastes bring it back. A clipboard that cannot be written is not remembered: the text is not there.
    async copy(text) {
      if (!text) return false;
      try { await write(text); } catch { return false; }
      guard.noteCopy(text);
      return true;
    },
    // The text to paste, or null when there is none to paste: the clipboard cannot be read, is empty, or holds what did not come from inside.
    async paste() {
      let text;
      try { text = await read(); } catch { return null; }
      if (!text) return null;
      if (!guard.allows(text)) { blocked('paste', { target: 'terminal', bytes: size(text) }); return null; }
      return text;
    },
  };
}
