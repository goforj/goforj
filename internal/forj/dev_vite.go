package forj

import (
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"

	"github.com/goforj/goforj/internal/devwatch"
	"github.com/goforj/goforj/project"
)

// devFrontend identifies one SPA even when several Apps use the same asset name.
type devFrontend struct {
	app, asset string
}

// devFrontendEvent carries a bound URL or process exit back to the session loop.
type devFrontendEvent struct {
	frontend devFrontend
	url      string
}

// devViteServers keeps URL discovery scoped to one watcher generation.
type devViteServers struct {
	events chan devFrontendEvent
	urls   map[devFrontend]string
}

// startViteServers launches the selected Apps' frontends after dependency setup and initial asset preparation.
func (r *devWatcherRuntime) startViteServers() *devViteServers {
	servers := &devViteServers{events: make(chan devFrontendEvent), urls: make(map[devFrontend]string)}
	for _, app := range selectedStructuredDevApps(r.session.config) {
		for asset, spa := range app.config.SPAs {
			if spa.Vite {
				frontend := devFrontend{app.name, asset}
				servers.urls[frontend] = ""
				r.controller.wait.Add(1)
				go servers.run(r, frontend, spa.Path)
			}
		}
	}
	return servers
}

// run supervises the npm process tree alongside the App and reports the address chosen by Vite.
func (s *devViteServers) run(r *devWatcherRuntime, frontend devFrontend, directory string) {
	c := r.controller
	defer c.wait.Done()
	notify := func(address string) {
		select {
		case s.events <- devFrontendEvent{frontend, address}:
		case <-c.ctx.Done():
		}
	}
	name := frontend.app + "/" + frontend.asset + " Vite"
	stdout := &devwatchWriter{out: c.outWriter, orchestrationOut: c.outWriter, stream: "stdout", watcher: name, streamer: r.session.streamer}
	// Vite groups bound addresses, with local URLs first, on startup and after a port change.
	var reported bool
	stdout.onLine = func(line string) {
		address := viteServerURL(line)
		if address != "" && !reported {
			notify(address)
		}
		reported = address != ""
	}
	command := devwatch.Command{
		Args: []string{"bash", "-c", "exec npm run --silent dev -- --clearScreen false --logLevel info"},
		Dir:  strings.TrimSpace(directory), Stdout: stdout,
		Stderr: newDevwatchWriter(c.errWriter, r.session.streamer, "stderr", name, nil),
	}
	exit, err := c.supervisor.Run(c.ctx, name, command)
	if c.ctx.Err() == nil {
		notify("")
		if err == nil {
			err = fmt.Errorf("exit code %d", exit.ExitCode)
		}
		fmt.Fprintf(c.errWriter, "%s stopped (%v). Restart dev watchers to retry.\n", name, err)
	}
}

// viteServerURL reads Vite's bound address, including ANSI-styled ports and configured base paths.
func viteServerURL(line string) string {
	line = strings.TrimSpace(stripANSIForSearch(line))
	line = strings.TrimSpace(strings.TrimPrefix(line, "➜"))
	label, value, ok := strings.Cut(line, ":")
	if !ok || label != "Local" && label != "Network" {
		return ""
	}
	address := strings.TrimSpace(value)
	if label == "Network" {
		// Vite appends the interface name to network addresses.
		address, _, _ = strings.Cut(address, " ")
	}
	parsed, err := url.ParseRequestURI(address)
	if err != nil || parsed.Hostname() == "" || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.User != nil || strings.ContainsAny(address, " \t\r\n") {
		return ""
	}
	return address
}

// update clears stopped servers' URLs and announces each newly bound frontend alongside its Go App.
func (s *devViteServers) update(event devFrontendEvent, out io.Writer) {
	if event.url == "" {
		s.urls[event.frontend] = ""
		return
	}
	if s.urls[event.frontend] == event.url {
		return
	}
	s.urls[event.frontend] = event.url
	s.printFrontend(out, event.frontend, s.ownerWidth())
}

// ownerWidth includes pending frontends so columns stay aligned as servers report their URLs.
func (s *devViteServers) ownerWidth() int {
	var width int
	for frontend := range s.urls {
		width = max(width, len(frontend.app)+1+len(frontend.asset))
	}
	return width
}

// printFrontend identifies the App serving the API for a hot-reloading frontend.
func (s *devViteServers) printFrontend(out io.Writer, frontend devFrontend, ownerWidth int) {
	const hotReload = "Frontend (hot reload)"
	const embedded = "Go App (embedded frontend)"
	const row = "%-*s  %-*s  %s\n"
	const labelWidth = max(len(hotReload), len(embedded))
	address := s.urls[frontend]
	if address == "" {
		address = "Unavailable"
	}
	fmt.Fprintf(out, row, ownerWidth, frontend.app+"/"+frontend.asset, labelWidth, hotReload, address)
	backend := resolveAPIURL(nil)
	if prefix := project.AppEnvironmentPrefix(frontend.app); prefix != "" {
		backend = envValue(nil, prefix+"_APP_URL")
	}
	if backend != "" {
		fmt.Fprintf(out, row, ownerWidth, frontend.app, labelWidth, embedded, backend)
	}
}

// printURLs repeats active frontend URLs and configured resource links after the transcript scrolls.
func (s *devViteServers) printURLs(out io.Writer, config *project.Config) {
	keys := make([]devFrontend, 0, len(s.urls))
	for key := range s.urls {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].app == keys[j].app {
			return keys[i].asset < keys[j].asset
		}
		return keys[i].app < keys[j].app
	})
	ownerWidth := s.ownerWidth()
	for _, key := range keys {
		s.printFrontend(out, key, ownerWidth)
	}
	if len(keys) > 0 {
		return
	}
	for _, link := range collectDevToolLinks(config, nil) {
		fmt.Fprintf(out, "%s  %s\n", link.Label, link.URL)
	}
}
