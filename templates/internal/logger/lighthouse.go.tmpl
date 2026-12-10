package logger

import "goforj.dev/lighthouse/telemetry"

// AddLighthouseSink forwards entries using the timestamp captured by the App logger.
func (l *AppLogger) AddLighthouseSink(sink func(telemetry.LogEntry)) {
	l.AddSink(func(entry LogEntry) {
		sink(telemetry.LogEntry{Level: entry.Level, Message: entry.Message, Time: logEntryTimestamp(entry), Fields: entry.Fields})
	})
}
