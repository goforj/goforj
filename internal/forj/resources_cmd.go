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
	"text/tabwriter"
	"time"

	"goforj.dev/console"
	"goforj.dev/internal/build"
	"goforj.dev/internal/projectlayout"
	"goforj.dev/internal/resourceenv"
	"goforj.dev/project"
	"goforj.dev/str/v3"
)

// ResourcesListCmd inspects the selected App without building its binary.
type ResourcesListCmd struct {
	Check bool `help:"Include readiness checks from the running local App"`
	JSON  bool `help:"Print the inventory as JSON"`
}

// Signature keeps the developer inventory separate from the backup contract.
func (*ResourcesListCmd) Signature() string {
	return `name:"resources:list" help:"List configured resources for this App"`
}

// Run lists resources from the same Project files used by generation.
func (c *ResourcesListCmd) Run() error { return inspectResources(os.Stdout, "", "", c.Check, c.JSON) }

// ResourcesShowCmd explains a configured resource and its generated accessor.
type ResourcesShowCmd struct {
	Kind  string `arg:"" help:"Resource kind, such as cache or queue"`
	Name  string `arg:"" optional:"" help:"Logical resource name, defaults to the selected resource"`
	Check bool   `help:"Include readiness from the running local App"`
	JSON  bool   `help:"Print the resource as JSON"`
}

// Signature exposes a lookup by logical name even when the backend name differs.
func (*ResourcesShowCmd) Signature() string {
	return `name:"resources:show" help:"Show a resource's driver, configuration source and accessor"`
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
	components := projectDescribeAppComponents(config, app.Name)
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
	w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	if detail {
		item := items[0]
		fmt.Fprintf(w, "%s · %s · %s\n\n", console.Colorize(console.ColorBoldWhite, str.Of(string(item.Kind)).Pascal().String()), item.Name, app)
		fmt.Fprintf(w, "  Driver\t%s\n  Source\t%s\n", item.Driver, item.Source)
		if item.Backend != "" {
			fmt.Fprintf(w, "  Backend\t%s\n", item.Backend)
		}
		if len(item.Supported) > 0 {
			fmt.Fprintf(w, "  Supported\t%s\n", strings.Join(item.Supported, ", "))
		}
		if item.Accessor != "" {
			fmt.Fprintf(w, "  Accessor\t%s\n", item.Accessor)
		} else if item.Name != "default" || (item.Kind != project.ResourceSearch && item.Default) {
			fmt.Fprintln(w, "  Accessor\tnot found, run forj generate")
		}
		fmt.Fprintf(w, "  Health\t%s\n", item.Health)
	} else {
		label := "resources"
		if len(items) == 1 {
			label = "resource"
		}
		fmt.Fprintf(w, "%s · %d %s\n", console.Colorize(console.ColorBoldWhite, app), len(items), label)
		if len(items) == 0 {
			return w.Flush()
		}
		fmt.Fprintln(w)
		fmt.Fprint(w, "  Resource\tName\tDriver\tBackend")
		if check {
			fmt.Fprint(w, "\tHealth")
		}
		fmt.Fprintln(w)
		for _, item := range items {
			name := item.Name
			if item.Default && name != "default" {
				name += " (default)"
			}
			fmt.Fprintf(w, "  %s\t%s\t%s\t%s", str.Of(string(item.Kind)).Pascal().String(), name, item.Driver, cmp.Or(item.Backend, "-"))
			if check {
				fmt.Fprintf(w, "\t%s", item.Health)
			}
			fmt.Fprintln(w)
		}
	}
	return w.Flush()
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
			case probe.Driver != "" && project.CanonicalResourceDriver(item.Kind, probe.Driver) != item.Driver:
				items[i].Health = "driver mismatch"
			case probe.Status == "ok":
				items[i].Health = "ready"
			default:
				items[i].Health = "failed"
			}
			break
		}
	}
	return nil
}
