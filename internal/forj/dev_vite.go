package forj

import (
	"bytes"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"goforj.dev/console"
	"goforj.dev/internal/devwatch"
	"goforj.dev/project"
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
	appStarted chan struct{}
	events     chan devFrontendEvent
	urls       map[devFrontend]string
}

// startViteServers launches the selected Apps' frontends after dependency setup and initial asset preparation.
func (r *devWatcherRuntime) startViteServers() *devViteServers {
	servers := &devViteServers{appStarted: make(chan struct{}), events: make(chan devFrontendEvent), urls: make(map[devFrontend]string)}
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

// starterViteExecutable bypasses npm only for unchanged starters with a local executable.
// Custom scripts and configurations may rely on npm lifecycle hooks or its environment.
func starterViteExecutable(dir string) string {
	if runtime.GOOS == "windows" {
		return ""
	}
	bin := filepath.Join("node_modules", ".bin", "vite")
	if info, err := os.Stat(filepath.Join(dir, bin)); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return ""
	}
	if _, err := os.Lstat(filepath.Join(dir, ".npmrc")); !os.IsNotExist(err) {
		return ""
	}
	for _, alternate := range []string{"vite.config.js", "vite.config.mjs", "vite.config.cjs"} {
		if _, err := os.Lstat(filepath.Join(dir, alternate)); !os.IsNotExist(err) {
			return ""
		}
	}
	for _, kit := range []string{"vue", "react"} {
		if matchesStarterVite(dir, kit) {
			return bin
		}
	}
	return ""
}

// matchesStarterVite compares the files that control startup against the shipped starter.
func matchesStarterVite(dir, kit string) bool {
	for _, name := range []string{"package.json", "vite.config.ts", "goforj.env.ts"} {
		want, err := templatesFS.ReadFile("starter-kits/" + kit + "/frontend/" + name)
		if err != nil {
			return false
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(data, want) {
			return false
		}
	}
	return true
}

// run supervises the frontend process tree alongside the App and reports the address chosen by Vite.
func (s *devViteServers) run(r *devWatcherRuntime, frontend devFrontend, directory string) {
	c := r.controller
	defer c.wait.Done()
	notify := func(address string) {
		select {
		case s.events <- devFrontendEvent{frontend, address}:
		case <-c.ctx.Done():
		}
	}
	directory = strings.TrimSpace(directory)
	args := []string{"bash", "-c", "exec npm run --silent dev -- --clearScreen false --logLevel info"}
	if executable := starterViteExecutable(directory); executable != "" {
		args = []string{executable, "--clearScreen", "false", "--logLevel", "info"}
	} else {
		// Owner-defined hooks retain their original position after App startup.
		select {
		case <-s.appStarted:
		case <-c.ctx.Done():
			return
		}
	}
	name := frontend.app + "/" + frontend.asset + " Vite"
	stdout := &devwatchWriter{out: c.outWriter, orchestrationOut: c.outWriter, stream: "stdout", watcher: name, streamer: r.session.streamer}
	stdout.consumeLine = consumeViteBanner(notify)
	command := devwatch.Command{
		Args: args,
		Dir:  directory, Stdout: stdout,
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

// viteReadyLine allows a custom mode between the version and startup time.
var viteReadyLine = regexp.MustCompile(`^VITE v\d+\.\d+\.\d+\S*(?:\s+(?:\S+\s+)?ready in \d+ ms)?$`)

// consumeViteBanner replaces each server's startup output with the URL selected by Vite.
func consumeViteBanner(notify func(string)) func(string) bool {
	var started, reported, banner bool
	return func(line string) bool {
		if address := viteServerURL(line); address != "" {
			// Vite prints local addresses first, followed by one row per network interface.
			if !reported {
				notify(address)
			}
			started = true
			reported = true
			banner = true
			return true
		}
		reported = false
		text := viteOutputText(line)
		if text == "" {
			return !started || banner
		}
		banner = viteReadyLine.MatchString(text) || text == "Network: use --host to expose"
		return banner
	}
}

// viteOutputText removes terminal styling and the optional address marker.
func viteOutputText(line string) string {
	line = strings.TrimSpace(stripANSIForSearch(line))
	return strings.TrimSpace(strings.TrimPrefix(line, "➜"))
}

// viteServerURL reads Vite's bound address, including ANSI-styled ports and configured base paths.
func viteServerURL(line string) string {
	if !strings.Contains(line, "://") {
		return ""
	}
	line = viteOutputText(line)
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
	s.printFrontend(out, event.frontend)
}

// printFrontend keeps each SPA and its Go App together even when other watchers are logging.
func (s *devViteServers) printFrontend(out io.Writer, frontend devFrontend) {
	backend := resolveAPIURL(nil)
	if prefix := project.AppEnvironmentPrefix(frontend.app); prefix != "" {
		backend = envValue(nil, prefix+"_APP_URL")
	}

	var block strings.Builder
	fmt.Fprintln(&block, console.Colorize(console.ColorGray, "┏"), joinDevLifecycleFields("Dev URLs", frontend.app+"/"+frontend.asset))
	row := func(rail, label, address, mode string) {
		link := console.Colorize(console.ColorCyan, address)
		if address == "" {
			link = console.Colorize(console.ColorYellow, "Unavailable")
		}
		fmt.Fprintf(&block, "%s %-8s %s %s %s\n", console.Colorize(console.ColorGray, rail), label,
			console.Colorize(console.ColorGray, "→"), link, console.Colorize(console.ColorGray, "· "+mode))
	}
	if backend == "" {
		row("┗", "Frontend", s.urls[frontend], "hot reload")
	} else {
		row("┃", "Frontend", s.urls[frontend], "hot reload")
		row("┗", "Go App", backend, "embedded frontend")
	}
	io.WriteString(out, block.String())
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
	for _, key := range keys {
		s.printFrontend(out, key)
	}
	if len(keys) > 0 {
		return
	}
	for _, link := range collectDevToolLinks(config, nil) {
		fmt.Fprintf(out, "%s  %s\n", link.Label, link.URL)
	}
}
