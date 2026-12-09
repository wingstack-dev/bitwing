package logger

import (
	"context"
	"log/slog"
	"os"
	"strings"
)

type Logger struct{ log *slog.Logger }

var globalLogger = newLogger()

func Info(msg string, ctx map[string]any)             { globalLogger.Info(msg, ctx) }
func Error(msg string, err error, ctx map[string]any) { globalLogger.Error(msg, err, ctx) }
func (l *Logger) Info(msg string, ctx map[string]any) { l.write(slog.LevelInfo, msg, nil, ctx) }
func (l *Logger) Warn(msg string, ctx map[string]any) { l.write(slog.LevelWarn, msg, nil, ctx) }
func (l *Logger) Error(msg string, err error, ctx map[string]any) {
	l.write(slog.LevelError, msg, err, ctx)
}
func (l *Logger) write(level slog.Level, msg string, err error, fields map[string]any) {
	attrs := make([]slog.Attr, 0, len(fields)+1)
	for key, value := range fields {
		attrs = append(attrs, slog.Any(key, value))
	}
	if err != nil {
		attrs = append(attrs, slog.String("error", err.Error()))
	}
	l.log.LogAttrs(context.Background(), level, msg, attrs...)
}

// WithFields returns a logger with fields attached to every event.
func WithFields(fields ...any) *Logger { return &Logger{log: globalLogger.log.With(fields...)} }

func newLogger() *Logger {
	level := slog.LevelInfo
	switch strings.ToLower(os.Getenv("LOG_LEVEL")) {
	case "trace":
		level = slog.LevelDebug - 4
	case "fatal":
		level = slog.LevelError + 4
	case "panic":
		level = slog.LevelError + 8
	case "disabled":
		level = 127
	default:
		_ = level.UnmarshalText([]byte(os.Getenv("LOG_LEVEL")))
	}
	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) > 0 {
				return a
			}
			switch a.Key {
			case slog.TimeKey:
				return slog.String("timestamp", a.Value.Time().Format("2006-01-02T15:04:05.000Z07:00"))
			case slog.LevelKey:
				return slog.String("severity", strings.ToLower(a.Value.String()))
			case slog.MessageKey:
				a.Key = "message"
			}
			return a
		},
	})
	return &Logger{log: slog.New(handler).With("application", "bitwing")}
}
