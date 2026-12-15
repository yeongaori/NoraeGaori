//go:build testhooks

package logger

const HookClearLine = clearLine
const HookMaxErrorLogBytes = maxErrorLogBytes

type HookLockedWriter = lockedWriter

var HookConsole = &console
var HookConsoleIsTerminal = &consoleIsTerminal
var HookDebugMode = &debugMode
var HookDeriveTag = deriveTag
var HookEarlyBuf = &earlyBuf
var HookErrorLogFile = &errorLogFile
var HookInfoBadge = &infoBadge
var HookIsDigits = isDigits
var HookIsGeneratedPart = isGeneratedPart
var HookIsTerminal = isTerminal
var HookLogFile = &logFile
var HookLogFilePath = &logFilePath
var HookOutMu = &outMu
var HookOutput = &output
var HookProgressDecade = &progressDecade
var HookProgressLine = &progressLine
