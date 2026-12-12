import { Clipboard, Events } from '/wails/runtime.js';
export function OnFocusAlert(listener) { return Events.On('exam:unfocus-alert', event => listener(event.data)); }
// A workspace exam's terminal output and the server's messages (docs/workspace/relay-protocol.md), which the Go side holds the connection for.
export function OnWorkspaceOutput(listener) { return Events.On('workspace:output', event => listener(event.data)); }
export function OnWorkspaceMessage(listener) { return Events.On('workspace:message', event => listener(event.data)); }
// The operating system's clipboard, for the terminal's Ctrl+Shift+C and Ctrl+Shift+V. It is read and written by the application through the runtime it hands the
// page (no method of ours, so no generated binding), not by the page, which a webview may have to ask the person to allow.
export function ReadClipboard() { return Clipboard.Text(); }
export function WriteClipboard(text) { return Clipboard.SetText(text); }
export { TestScreenshot, CloseCompletedWindow, CheckCapturePermission, AcknowledgeRules, ReportAlertFailure, Login, RetryLoad, Snapshot, UpdateAnswers, Submit, Advance, Retry, RequestNetworkLock, Rules, CalcAllowedFunctions, CalcEvaluate, CalcEvaluateInt, CalcConvertFraction, CalcInspect, CalcOpened, CalcClosed, CalcModeChanged, CalcTabChanged, Version, WorkspaceRequest, WorkspaceInput, WorkspaceReconnect, RenderMarkdown } from '../bindings/exam-platform/apps/student/internal/client/service.js';
