package http

import "log/slog"

// loggerDefaulter lets WSConnConfig.Logger and SSEConnConfig.Logger reach
// connections that did not set their own.
type loggerDefaulter interface {
	defaultLogger(*slog.Logger)
}

// orDefault returns l, or slog.Default() when l is nil. slog.Default() drops
// debug records unless the program lowers its level, so a server that sets
// no logger sees warnings and no per-connection lines.
func orDefault(l *slog.Logger) *slog.Logger {
	if l != nil {
		return l
	}
	return slog.Default()
}
