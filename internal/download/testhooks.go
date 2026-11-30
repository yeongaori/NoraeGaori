//go:build testhooks

package download

const HookUserAgent = userAgent

var HookStallTimeout = &stallTimeout
var HookEndProgress = &endProgress
var HookReadRateLimit = readRateLimit
var HookShowProgress = &showProgress
