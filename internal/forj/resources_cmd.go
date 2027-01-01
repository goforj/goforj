package forj

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/build"
	"goforj.dev/internal/descriptor"
	"goforj.dev/internal/projectlayout"
	"goforj.dev/internal/resourceenv"
	"goforj.dev/project"
	"goforj.dev/str/v3"
)

// ResourcesListCmd inspects the selected App without building its binary.
type ResourcesListCmd struct {
	Check bool
	JSON  bool
}

// Define keeps the developer inventory separate from the backup contract.
func (c *ResourcesListCmd) Define(cmd *command.Command) {
	cmd.Name("resources:list").Summary("List configured resources for this App")
	cmd.Flag(&c.Check).Help("Include readiness checks from the running local App")
	cmd.Flag(&c.JSON).Help("Print the inventory as JSON")
}

// Run lists resources from the same Project files used by generation.
func (c *ResourcesListCmd) Run() error { return inspectResources(os.Stdout, "", "", c.Check, c.JSON) }

// ResourcesShowCmd explains a configured resource and its generated accessor.
type ResourcesShowCmd struct {
	Kind  string
	Name  string
	Check bool
	JSON  bool
}

// Define exposes a lookup by logical name even when the backend name differs.
func (c *ResourcesShowCmd) Define(cmd *command.Command) {
	cmd.Name("resources:show").Summary("Show a resource's driver, configuration source and accessor")
	cmd.Arg(&c.Kind).Help("Resource kind, such as cache or queue")
	cmd.Arg(&c.Name).Optional().Help("Logical resource name, defaults to the selected resource")
	cmd.Flag(&c.Check).Help("Include readiness from the running local App")
	cmd.Flag(&c.JSON).Help("Print the resource as JSON")
}

// Run narrows the inventory before making any optional readiness request.
func (c *ResourcesShowCmd) Run() error {
	return inspectResources(os.Stdout, c.Kind, c.Name, c.Check, c.JSON)
}

// inspectResources reads the same dotenv layers as generation, independent of any stale App binary.
func inspectResources(out io.Writer, kind, name string, check, asJSON bool) error {
	config, err := project.LoadProjectConfig()
	if err != nil {
		return err
	}
	app := build.ActiveApp()
	apps := projectlayout.RuntimeApps(".", config)
	index := slices.IndexFunc(apps, func(a project.App) bool { return a.Name == app.Name })
	if index < 0 {
		return fmt.Errorf("unknown App %q", app.Name)
	}
	values, err := resourceenv.ReadProjectEnvironment(".")
	if err != nil {
		return fmt.Errorf("cannot read resource configuration, check .env and .env.example")
	}
	components := descriptor.AppComponents(config, app.Name)
	items := resourceInventory(components, app, apps, values)
	if kind != "" {
		i := slices.IndexFunc(items, func(item inventoryItem) bool {
			return strings.EqualFold(string(item.Kind), kind) && (strings.EqualFold(item.Name, name) || name == "" && item.Default)
		})
		if i < 0 {
			name = cmp.Or(name, "default")
			prefix := "forj"
			if app.Name != project.DefaultAppName {
				prefix += " " + app.Name
			}
			return fmt.Errorf("no %q resource named %q in %s, run %s resources:list to see configured names", kind, name, app.Name, prefix)
		}
		items = items[i : i+1]
		items[0].Accessor = inventoryAccessor(items[0])
	}
	if check {
		if !components.WebAPI && !components.WebUI {
			return fmt.Errorf("App %s has no HTTP readiness endpoint", app.Name)
		}
		port := cmp.Or(values[appScopedEnvKey(app, "PORT")], values[appScopedEnvKey(app, "API_HTTP_PORT")], strconv.Itoa(3000+index))
		token := cmp.Or(values[appScopedEnvKey(app, "APP_DIAG_TOKEN")], values["APP_DIAG_TOKEN"])
		if err := checkInventory(items, app.Name, port, token); err != nil {
			return err
		}
	}
	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(struct {
			App       string          `json:"app"`
			Resources []inventoryItem `json:"resources"`
		}{app.Name, items})
	}
	return printInventory(out, app.Name, items, kind != "", check)
}

// printInventory keeps the list compact and reserves configuration details for a single lookup.
func printInventory(out io.Writer, app string, items []inventoryItem, detail, check bool) error {
	if detail {
		item := items[0]
		title := str.Of(string(item.Kind)).Pascal().String() + " · " + item.Name + " · " + app
		_, err := fmt.Fprintln(out, inventoryHeading(title)+"\n\n"+inventoryDetails(item))
		return err
	}
	label := "resources"
	if len(items) == 1 {
		label = "resource"
	}
	title := inventoryHeading(fmt.Sprintf("%s · %d %s", app, len(items), label))
	if len(items) > 0 {
		title += "\n\n" + inventoryTable(items, check)
	}
	_, err := fmt.Fprintln(out, title)
	return err
}

// inventoryHeading keeps the App and resource name visible even in a narrow pane.
func inventoryHeading(title string) string {
	c := console.Default()
	if console.VisibleWidth(title)+2 <= c.Width() {
		return c.RenderSection(title)
	}
	return c.Wrap(c.RenderSection("")+" "+c.Style(title, console.ColorBoldWhite), c.Width())
}

// inventoryDetails keeps long configuration keys and driver lists aligned when they wrap.
func inventoryDetails(item inventoryItem) string {
	c := console.Default()
	fields := c.Summary().
		Row("Driver", item.Driver).
		Row("Source", item.Source)
	if item.Backend != "" {
		fields.Row("Backend", item.Backend)
	}
	if len(item.Supported) > 0 {
		fields.Row("Supported", strings.Join(item.Supported, ", "))
	}
	if item.Accessor != "" {
		fields.Row("Accessor", c.Colorize(console.ColorCyan, item.Accessor))
	} else if item.Name != "default" || item.Default {
		fields.Row("Accessor", "not found, run forj generate")
	}
	return fields.Row("Health", inventoryHealth(item.Health)).Render()
}

// inventoryTable omits the backend column when no queue needs a separate transport name.
func inventoryTable(items []inventoryItem, check bool) string {
	backend := slices.ContainsFunc(items, func(item inventoryItem) bool { return item.Backend != "" })
	headers := []string{"Resource", "Name", "Driver"}
	if backend {
		headers = append(headers, "Backend")
	}
	if check {
		headers = append(headers, "Health")
	}
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		name := item.Name
		if item.Default && name != "default" {
			name += " (default)"
		}
		row := []string{str.Of(string(item.Kind)).Pascal().String(), name, item.Driver}
		if backend {
			row = append(row, item.Backend)
		}
		if check {
			row = append(row, inventoryHealth(item.Health))
		}
		rows = append(rows, row)
	}
	width := 2 * (len(headers) - 1)
	for col, header := range headers {
		longest := len(header)
		for _, row := range rows {
			longest = max(longest, console.VisibleWidth(row[col]))
		}
		width += longest
	}
	c := console.Default()
	if width <= c.Width() {
		return c.RenderTable(headers, rows, console.TableCompact())
	}
	// Keep identifiers together in narrow terminal panes.
	blocks := make([]string, 0, len(rows))
	for _, row := range rows {
		title := c.Style(row[0]+" · "+row[1], console.StyleBold)
		fields := c.Summary()
		for i := 2; i < len(row); i++ {
			if row[i] != "" {
				fields.Row(headers[i], row[i])
			}
		}
		blocks = append(blocks, c.Wrap(title, c.Width())+"\n"+fields.Render())
	}
	return strings.Join(blocks, "\n\n")
}

// inventoryHealth keeps the status readable without color, including when a probe is missing.
func inventoryHealth(status string) string {
	color := console.ColorGray
	switch status {
	case "ready":
		color = console.ColorGreen
	case "failed":
		color = console.ColorRed
	case "driver mismatch":
		color = console.ColorYellow
	}
	return console.Colorize(color, status)
}

// checkInventory queries the local App once and never forwards its diagnostic token to a redirect.
func checkInventory(items []inventoryItem, app, port, token string) error {
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return fmt.Errorf("invalid HTTP port for %s", app)
	}
	if token == "" {
		return fmt.Errorf("set APP_DIAG_TOKEN to inspect individual readiness checks")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/-/ready", n), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return fmt.Errorf("cannot reach %s readiness on localhost:%d, start the App first", app, n)
	}
	defer resp.Body.Close()
	var report struct {
		App    string
		Checks []struct{ Type, Name, Status, Driver string }
	}
	if (resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusServiceUnavailable) || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&report) != nil || report.App != app {
		return fmt.Errorf("expected a readiness response from %s on localhost:%d", app, n)
	}
	if report.Checks == nil {
		return fmt.Errorf("readiness details unavailable for %s, verify APP_DIAG_TOKEN", app)
	}
	for i, item := range items {
		items[i].Health = "no probe"
		for _, probe := range report.Checks {
			kind := probe.Type
			if kind == "db" {
				kind = "database"
			}
			if kind != string(item.Kind) || probe.Name != item.Name {
				continue
			}
			switch {
			case probe.Status != "ok":
				items[i].Health = "failed"
			case probe.Driver != "" && project.CanonicalResourceDriver(item.Kind, probe.Driver) != item.Driver:
				items[i].Health = "driver mismatch"
			default:
				items[i].Health = "ready"
			}
			break
		}
	}
	return nil
}
