//go:build !android

package mobile

func redirectLogsToLogcat() {
	// No-op on desktop — log output goes to stderr normally.
}
