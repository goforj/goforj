package migrations

import "github.com/goforj/goforj/schema"

// init includes this migration in its connection stream.
func init() { Migrations.Add(SeedMonitors{}) }

// SeedMonitors owns the seed monitors migration.
type SeedMonitors struct{}

// Up applies seed monitors.
func (SeedMonitors) Up(s *schema.Editor) {
	insert := `INSERT INTO monitors (name, monitor_type, target, interval_seconds, timeout_ms, enabled) VALUES
('Google', 'http', 'https://www.google.com', 60, 5000, TRUE),
('Cloudflare', 'http', 'https://www.cloudflare.com', 60, 5000, TRUE),
('GitHub', 'http', 'https://github.com', 60, 5000, TRUE),
('Wikipedia', 'http', 'https://www.wikipedia.org', 60, 5000, TRUE),
('NPM Registry', 'http', 'https://registry.npmjs.org/-/ping', 60, 5000, TRUE),
('Go Proxy', 'http', 'https://proxy.golang.org', 60, 5000, TRUE),
('TCP Cloudflare 443', 'tcp', 'www.cloudflare.com:443', 60, 5000, TRUE),
('Ping Google DNS', 'ping', '8.8.8.8', 60, 5000, TRUE),
('DNS Cloudflare A', 'dns', 'cloudflare.com|A', 60, 5000, TRUE),
('TLS GitHub', 'tls', 'https://github.com', 60, 5000, TRUE),
('Keyword Example', 'http_keyword', 'https://example.com|Example Domain', 60, 5000, TRUE),
('JSON Query HttpBin', 'http_json_query', 'https://httpbin.org/json|slideshow.author|Yours Truly', 60, 5000, TRUE),
('WebSocket Echo', 'websocket', 'wss://echo.websocket.org', 60, 5000, TRUE),
('Steam Server (Example)', 'steam', 'example.com:27015', 60, 5000, FALSE),
('Docker Container (Example)', 'docker', 'demo-container|unix:///var/run/docker.sock', 60, 5000, FALSE),
('Push Monitor', 'push', 'push-monitor-token', 60, 5000, TRUE)`
	if s.Dialect() == "mysql" {
		s.SQL("INSERT IGNORE" + insert[len("INSERT"):])
	} else {
		s.SQL(insert + " ON CONFLICT DO NOTHING")
	}
}

// Down reverses seed monitors.
func (SeedMonitors) Down(s *schema.Editor) {
	s.SQL(`DELETE FROM monitors WHERE name IN ('Google', 'Cloudflare', 'GitHub', 'Wikipedia', 'NPM Registry', 'Go Proxy', 'TCP Cloudflare 443', 'Ping Google DNS', 'DNS Cloudflare A', 'TLS GitHub', 'Keyword Example', 'JSON Query HttpBin', 'WebSocket Echo', 'Steam Server (Example)', 'Docker Container (Example)', 'Push Monitor')`)
}
